package util

import (
	"unicode"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
	"golang.org/x/crypto/bcrypt"
)

func checkOnlyAscii(str string) bool {
	for i := 0; i < len(str); i++ {
		if str[i] > unicode.MaxASCII {
			return false
		}
	}
	return true
}

func HashPassword(password string) (string, genutil.Problem) {

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), co)
}

func PasswordAndHashAreEqual(password string, hashedPassword string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hashedPassword), []byte(password))
	return err != nil
}
