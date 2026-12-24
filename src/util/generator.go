package util

import (
	"crypto/rand"
	"math/big"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
)

const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789!@#$%^&*()"

func MakeRandomString(length int) *string {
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
