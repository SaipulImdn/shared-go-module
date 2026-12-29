package transactionlog

import "strconv"

// CodeWithoutEnvelope is the response code to log for a response that carries no {response_code} envelope, such as
// a file or an image. A successful one is "00", like a successful envelope, so dashboards that count responses whose
// code is not "00" do not count downloads as failures. Any other status keeps the HTTP status as its code.
func CodeWithoutEnvelope(status int) string {
	if status >= 200 && status < 300 {
		return "00"
	}
	return strconv.Itoa(status)
}
