package util

import (
	"crypto/rand"
	"math/big"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
)

const alphanumeric = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
const charset = alphanumeric + "!@#$%^&*()"

func MakeRandomString(length int) *string {
	return makeRandomFrom(charset, length)
}

// MakeRandomAlphanumeric is MakeRandomString with only letters and numbers. For what people
// put in scripts and config files, where the other characters can mean something.
func MakeRandomAlphanumeric(length int) string {
	return *makeRandomFrom(alphanumeric, length)
}

func makeRandomFrom(charset string, length int) *string {
	result := make([]byte, length)
	max := big.NewInt(int64(len(charset)))

	for i := range result {
		num, err := rand.Int(rand.Reader, max)
		if err != nil {
			log.Abort("Unable to generate a random string: %v", err)
		}
		result[i] = charset[num.Int64()]
	}
	str := string(result)
	return &str
}

func MakeSafeString() string {
	return rand.Text()
}

func MakeServerError() *genutil.Problem {
	return &genutil.Problem{
		ProblemType: genutil.ProblemType_SERVER_ERROR,
		Message:     "Server error",
	}
}

func MakeServerErrorList() *genutil.ProblemList {
	slice := make([]*genutil.Problem, 1)
	slice[0] = MakeServerError()
	return &genutil.ProblemList{
		Problems: slice,
	}
}
