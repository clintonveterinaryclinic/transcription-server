package microphone

import (
	"strings"
	"testing"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// TestNormalizeURL checks which URLs are allowed, that the same address is always
// written the same way, and what we connect to
//
// # Parameters
//
//   - t:
func TestNormalizeURL(t *testing.T) {
	for str, want := range map[string]struct {
		url, address string
		tls          bool
	}{
		"http://10.0.0.5:50051":                {"http://10.0.0.5:50051", "10.0.0.5:50051", false},
		" HTTP://Front_Desk.local:050051/ ":    {"http://front_desk.local:50051", "front_desk.local:50051", false},
		"http://transcription-microphone:80":   {"http://transcription-microphone", "transcription-microphone:80", false},
		"http://a:443":                         {"http://a:443", "a:443", false},
		"https://microphones.example.com":      {"https://microphones.example.com", "microphones.example.com:443", true},
		"https://microphones.example.com:443/": {"https://microphones.example.com", "microphones.example.com:443", true},
		"https://a:":                           {"https://a", "a:443", true},
		"http://[FE80::0:1]:50051":             {"http://[fe80::1]:50051", "[fe80::1]:50051", false},
		"https://[::1]":                        {"https://[::1]", "[::1]:443", true},
	} {
		got, problem := NormalizeURL(str)
		if problem != nil || got != want.url {
			t.Errorf("%q: got %q, %v, want %q", str, got, problem, want.url)
			continue
		}
		if again, problem := NormalizeURL(got); problem != nil || again != got {
			t.Errorf("%q: got %q, %v the second time", got, again, problem)
		}
		if address, tls, err := SplitURL(got); err != nil || address != want.address || tls != want.tls {
			t.Errorf("%q: got %q, %v, %v, want %q, %v", got, address, tls, err, want.address, want.tls)
		}
	}

	for _, str := range []string{
		"", " ", "10.0.0.5", "10.0.0.5:50051", "localhost:50051", "ftp://a", "://a", "http://", "http://:50051", "http:///",
		"http://a:0", "http://a:65536", "http://a:-1", "http://a:x", "http://a/path", "http://a?x=1", "http://a?", "http://a#x",
		"http://user:password@a", "http://a b", "http://-a", "http://a,b", "http://ä.example.com", "http://[fe80::1%25eth0]",
		"http://" + strings.Repeat("a", 254),
	} {
		if got, problem := NormalizeURL(str); got != "" || problem.GetField() != genutil.Field_URL || problem.GetProblemType() != genutil.ProblemType_INVALID_INPUT {
			t.Errorf("%q: got %q, %v", str, got, problem)
		}
	}
}
