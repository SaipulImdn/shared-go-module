package transactionlog

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SaipulImdn/pixora-module/reqid"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

type loggedTransport struct {
	service string
	logger  *zap.Logger
	base    http.RoundTripper
}

// InstallDefaultTransport records outgoing HTTP service hops and propagates
// request IDs for clients that use the standard transport. Call during startup.
func InstallDefaultTransport(service string, logger *zap.Logger) {
	base := http.DefaultTransport
	if base == nil {
		return
	}
	if _, installed := base.(*loggedTransport); installed {
		return
	}
	http.DefaultTransport = NewTransport(service, logger, base)
}

// NewTransport wraps a custom transport with the same service-hop logging.
//
// Outgoing-call events are request/response logs, like the inbound access log,
// so they are emitted regardless of the logger's level: with DEBUG off a
// service still records every downstream call. Only the level filter is
// bypassed; the logger's sinks and encoding are unchanged.
func NewTransport(service string, logger *zap.Logger, base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	if logger != nil {
		logger = logger.WithOptions(zap.WrapCore(func(core zapcore.Core) zapcore.Core {
			return alwaysEnabledCore{core}
		}))
	}
	return &loggedTransport{service: service, logger: logger, base: base}
}

// alwaysEnabledCore reports every level as enabled and writes straight to the
// wrapped core, skipping that core's own level check.
type alwaysEnabledCore struct{ zapcore.Core }

func (alwaysEnabledCore) Enabled(zapcore.Level) bool { return true }

func (c alwaysEnabledCore) With(fields []zapcore.Field) zapcore.Core {
	return alwaysEnabledCore{c.Core.With(fields)}
}

func (c alwaysEnabledCore) Check(entry zapcore.Entry, checked *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	return checked.AddCore(entry, c)
}

func (t *loggedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	id := reqid.FromContext(request.Context())
	if id == "" {
		id = reqid.FromHeaderOrGenerate(request.Header.Get(reqid.Header))
	}
	request.Header.Set(reqid.Header, id)
	userID, username := IdentityFromContext(request.Context())
	sessionID := request.Header.Get("X-Session-ID")
	if sessionID == "" {
		sessionID = SessionIDFromContext(request.Context())
	}
	started := time.Now()
	body, bodySize := outgoingBody(request)
	response, err := t.base.RoundTrip(request)
	if err != nil {
		finished := time.Now()
		entry := NewEvent(t.service, request.Method, requestPath(request), id, sessionID, username, userID, 0, "transport_error", started, finished, requestHeader(request), body, OmittedBody("upstream request failed", 0), bodySize, 0, false)
		entry.Event = "http.client.completed"
		entry.Level = "error"
		entry.UpstreamService = request.URL.Host
		entry.UpstreamTimeMS = finished.Sub(started).Milliseconds()
		entry.Endpoint = endpoint(request)
		entry.Path = entry.Endpoint
		Log(t.logger, entry)
		return nil, err
	}
	response.Body = &loggedResponseBody{
		ReadCloser: response.Body, logger: t.logger, service: t.service, request: request,
		requestID: id, sessionID: sessionID, username: username, userID: userID, requestBody: body, requestSize: bodySize, started: started,
		status: response.StatusCode, contentType: response.Header.Get("Content-Type"), upstream: request.URL.Host,
	}
	return response, nil
}

func (t *loggedTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

type loggedResponseBody struct {
	io.ReadCloser
	logger       *zap.Logger
	service      string
	request      *http.Request
	requestID    string
	sessionID    string
	username     string
	userID       string
	requestBody  []byte
	requestSize  int64
	started      time.Time
	status       int
	contentType  string
	upstream     string
	response     bytes.Buffer
	responseSize int64
	once         sync.Once
}

func (body *loggedResponseBody) Read(buffer []byte) (int, error) {
	n, err := body.ReadCloser.Read(buffer)
	body.responseSize += int64(n)
	if n > 0 && isJSON(body.contentType) && body.response.Len() < DefaultBodyLimit {
		remaining := DefaultBodyLimit - body.response.Len()
		captured := n
		if captured > remaining {
			captured = remaining
		}
		_, _ = body.response.Write(buffer[:captured])
	}
	if err == io.EOF {
		body.finish()
	}
	return n, err
}

func (body *loggedResponseBody) Close() error {
	err := body.ReadCloser.Close()
	body.finish()
	return err
}

func (body *loggedResponseBody) finish() {
	body.once.Do(func() {
		finished := time.Now()
		responseBody := body.response.Bytes()
		if !isJSON(body.contentType) && body.responseSize > 0 {
			responseBody = OmittedBodyType("non-JSON response body", body.responseSize, body.contentType)
		} else if body.responseSize > int64(DefaultBodyLimit) {
			responseBody = TruncatedBody(responseBody, body.responseSize)
		}
		rc := CodeWithoutEnvelope(body.status)
		var envelope struct {
			ResponseCode      string `json:"response_code"`
			ResponseCodeCamel string `json:"responseCode"`
			RC                string `json:"rc"`
		}
		if json.Unmarshal(responseBody, &envelope) == nil {
			switch {
			case envelope.ResponseCode != "":
				rc = envelope.ResponseCode
			case envelope.ResponseCodeCamel != "":
				rc = envelope.ResponseCodeCamel
			case envelope.RC != "":
				rc = envelope.RC
			}
		}
		entry := NewEvent(body.service, body.request.Method, requestPath(body.request), body.requestID,
			body.sessionID, body.username, body.userID, body.status, rc, body.started, finished,
			requestHeader(body.request), body.requestBody, responseBody, body.requestSize, body.responseSize, false)
		entry.Event = "http.client.completed"
		entry.UpstreamService = body.upstream
		entry.UpstreamStatus = strconv.Itoa(body.status)
		entry.UpstreamTimeMS = finished.Sub(body.started).Milliseconds()
		entry.Endpoint = endpoint(body.request)
		entry.Path = entry.Endpoint
		Log(body.logger, entry)
	})
}

func outgoingBody(request *http.Request) ([]byte, int64) {
	if request.Body == nil || !isJSON(request.Header.Get("Content-Type")) || request.ContentLength <= 0 {
		return nil, max64(0, request.ContentLength)
	}
	if request.ContentLength > int64(DefaultBodyLimit) {
		return OmittedBody("body exceeds log limit", request.ContentLength), request.ContentLength
	}
	raw, err := io.ReadAll(request.Body)
	request.Body = io.NopCloser(bytes.NewReader(raw))
	if err != nil {
		return nil, int64(len(raw))
	}
	return raw, int64(len(raw))
}

func requestHeader(request *http.Request) RequestHeader {
	deviceType, _ := strconv.Atoi(request.Header.Get("X-Device-Type"))
	if deviceType != 1 && deviceType != 2 {
		deviceType = 0
	}
	header := RequestHeader{
		DeviceID: request.Header.Get("X-Device-ID"), DeviceType: deviceType,
		DeviceModel: request.Header.Get("X-Device-Model"), AppVersion: request.Header.Get("X-App-Version"),
		OSVersion: request.Header.Get("X-OS-Version"), IPAddress: firstIP(request.Header.Get("X-Forwarded-For")),
	}
	original := RequestHeaderFromContext(request.Context())
	if header.DeviceID == "" {
		header.DeviceID = original.DeviceID
	}
	if header.DeviceType == 0 {
		header.DeviceType = original.DeviceType
	}
	if header.DeviceModel == "" {
		header.DeviceModel = original.DeviceModel
	}
	if header.AppVersion == "" {
		header.AppVersion = original.AppVersion
	}
	if header.OSVersion == "" {
		header.OSVersion = original.OSVersion
	}
	if header.IPAddress == "" {
		header.IPAddress = original.IPAddress
	}
	return header
}

func endpoint(request *http.Request) string {
	if request.URL == nil {
		return "unknown"
	}
	return request.URL.Host + NormalizeEndpoint(request.URL.EscapedPath())
}

func requestPath(request *http.Request) string {
	if request.URL == nil {
		return "unknown"
	}
	return NormalizeEndpoint(request.URL.EscapedPath())
}

func isJSON(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "json")
}

func firstIP(value string) string {
	if first, _, found := strings.Cut(value, ","); found {
		return strings.TrimSpace(first)
	}
	return strings.TrimSpace(value)
}

func max64(value, minimum int64) int64 {
	if value < minimum {
		return minimum
	}
	return value
}
