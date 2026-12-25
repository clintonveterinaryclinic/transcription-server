package util

import (
	"strconv"
	"unicode/utf8"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

// Caller should trim spaces from the string.
func GetNormalFieldStrRangeProblem(field genutil.Field, str string, maxLen, minLen int, required bool) *genutil.Problem {

	if len(str) == 0 {
		if required {
			return makeInvalidInputProblem(field, "Required")
		}
		return nil
	}

	len := utf8.RuneCountInString(str)
	if len < minLen {
		if minLen == 1 {
			return makeInvalidInputProblem(field, "Must be at least 1 character")
		}
		return makeInvalidInputProblem(field, "Must be at least "+strconv.Itoa(minLen)+" characters long")
	}
	if len > maxLen {
		if maxLen == 1 {
			return makeInvalidInputProblem(field, "Must be at most 1 character long")
		}
		return makeInvalidInputProblem(field, "Must be at most "+strconv.Itoa(maxLen)+" characters long")
	}
	return nil
}

func GetNormalFieldIntRangeProblem(field genutil.Field, num, maxSize, minSize int) *genutil.Problem {
	if num < minSize {
		return makeInvalidInputProblem(field, "Must be at least "+strconv.Itoa(minSize))
	}
	if num > maxSize {
		return makeInvalidInputProblem(field, "Must be at most "+strconv.Itoa(maxSize))
	}
	return nil
}

func makeInvalidInputProblem(field genutil.Field, message string) *genutil.Problem {
	return &genutil.Problem{
		ProblemType: *genutil.ProblemType_INVALID_INPUT.Enum(),
		Field:       new(field),
		Message:     message,
	}
}
