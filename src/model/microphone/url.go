package microphone

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// Underscores aren't allowed in a hostname, but Docker containers can have them
var hostnamePattern = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_.-]*[a-z0-9_])?$`)

// Longest hostname that DNS allows
const maxHostnameLen = 253

// Ports that are used if there isn't one in the URL
var defaultPorts = map[string]string{"http": "80", "https": "443"}

// NormalizeURL checks the URL of a microphone server, and always writes the same
// address the same way. Otherwise a server could be added twice.
//
// # Parameters
//
//   - str: Like http://10.0.0.5:50051 or https://microphones.example.com
//
// # Returns
//
//   - string: The URL in lowercase, without a slash at the end or a port that is the default
//   - *genutil.Problem: Safe to send to the client. Nil if the URL is valid.
func NormalizeURL(str string) (string, *genutil.Problem) {
	str = strings.TrimSpace(str)
	if str == "" {
		return "", makeURLProblem("Required")
	}
	parsed, err := url.Parse(str)
	if err != nil || defaultPorts[parsed.Scheme] == "" {
		// Without http://, the hostname can be read as the scheme
		if !strings.Contains(str, "://") {
			return "", makeURLProblem("Must start with http:// or https://")
		}
		return "", makeURLProblem("Must be a valid http:// or https:// URL")
	}
	if parsed.User != nil || strings.Trim(parsed.Path, "/") != "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return "", makeURLProblem("Can only have a hostname or IP address, and a port")
	}

	host := strings.ToLower(parsed.Hostname())
	if address, err := netip.ParseAddr(host); err == nil && address.Zone() == "" {
		host = address.String()
		if address.Is6() {
			host = "[" + host + "]"
		}
	} else if len(host) > maxHostnameLen || !hostnamePattern.MatchString(host) {
		return "", makeURLProblem("Must have a valid hostname or IP address")
	}

	port := parsed.Port()
	if port == "" {
		// Also when it ends with a colon
		return parsed.Scheme + "://" + host, nil
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", makeURLProblem("The port must be from 1 to 65535")
	}
	if port = strconv.FormatUint(number, 10); port == defaultPorts[parsed.Scheme] {
		return parsed.Scheme + "://" + host, nil
	}
	return parsed.Scheme + "://" + host + ":" + port, nil
}

// SplitURL gets what is needed to connect to a microphone server.
//
// # Parameters
//
//   - normalized: URL from NormalizeURL
//
// # Returns
//
//   - string: host:port
//   - bool: If it uses TLS
//   - error: If the URL isn't valid, because someone changed it in the database
func SplitURL(normalized string) (string, bool, error) {
	parsed, err := url.Parse(normalized)
	if err != nil {
		return "", false, err
	}
	address := parsed.Host
	if parsed.Port() == "" {
		address += ":" + defaultPorts[parsed.Scheme]
	}
	return address, parsed.Scheme == "https", nil
}

func makeURLProblem(message string) *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_INVALID_INPUT,
		Message:     message,
		Field:       new(genutil.Field_URL),
	}
}
