// Shared cassette fixtures for the monitor package's HTTP tests. They were
// split out of parser_test.go when that file moved to internal/app/query with
// Task 2.19, because dozens of monitor tests build their traces with them.

package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func buildRecordFixture(t *testing.T, url string, isStream bool, reqBody string, resBody string) []byte {
	return buildRecordFixtureWithStatus(t, url, isStream, "200 OK", reqBody, resBody)
}

func buildRecordFixtureWithStatus(t *testing.T, url string, isStream bool, status string, reqBody string, resBody string) []byte {
	t.Helper()

	reqHeader := "POST " + url + " HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/json\r\n\r\n"
	resHeader := "HTTP/1.1 " + status + "\r\nContent-Type: application/json\r\n\r\n"
	if isStream {
		resHeader = "HTTP/1.1 " + status + "\r\nContent-Type: text/event-stream\r\n\r\n"
	}

	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:     "req_1",
			Time:          time.Date(2026, 3, 27, 8, 0, 0, 0, time.UTC),
			Model:         "gpt-5.1-codex",
			URL:           url,
			Method:        "POST",
			StatusCode:    parseHTTPStatusCode(status),
			DurationMs:    100,
			TTFTMs:        10,
			ClientIP:      "127.0.0.1",
			ContentLength: int64(len(resBody)),
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(reqHeader)),
			ReqBodyLen:   int64(len(reqBody)),
			ResHeaderLen: int64(len(resHeader)),
			ResBodyLen:   int64(len(resBody)),
			IsStream:     isStream,
		},
	}

	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}

	var payload strings.Builder
	payload.WriteString(reqHeader)
	payload.WriteString(reqBody)
	payload.WriteByte('\n')
	payload.WriteString(resHeader)
	payload.WriteString(resBody)

	return append(prelude, []byte(payload.String())...)
}

func parseHTTPStatusCode(status string) int {
	fields := strings.Fields(status)
	if len(fields) == 0 {
		return 200
	}
	switch fields[0] {
	case "429":
		return 429
	case "503":
		return 503
	default:
		return 200
	}
}
