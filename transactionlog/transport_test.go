package transactionlog

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// A service running with DEBUG off has its application logger at warn, but
// outgoing-call events are request/response logs and must still be recorded.
func TestNewTransport_LogsRegardlessOfAppLevel(t *testing.T) {
	core, logs := observer.New(zapcore.WarnLevel)
	appLogger := zap.New(core)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response_code":"00","response_desc":"ok"}`))
	}))
	defer server.Close()

	client := &http.Client{Transport: NewTransport("test-service", appLogger, http.DefaultTransport)}
	resp, err := client.Get(server.URL + "/ping")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if logs.Len() == 0 {
		t.Fatal("outgoing call was not logged although the logger level is warn")
	}
	if got := logs.All()[0].Level; got != zapcore.InfoLevel {
		t.Errorf("successful call logged at %v, want info", got)
	}
}

// The wrapper must not change what the caller's own logger does elsewhere.
func TestNewTransport_DoesNotLoosenCallerLogger(t *testing.T) {
	core, _ := observer.New(zapcore.WarnLevel)
	appLogger := zap.New(core)

	_ = NewTransport("test-service", appLogger, http.DefaultTransport)

	if appLogger.Core().Enabled(zapcore.InfoLevel) {
		t.Error("wrapping the transport must not enable info on the caller's logger")
	}
}
