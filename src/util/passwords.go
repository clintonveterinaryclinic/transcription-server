package util

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"golang.org/x/crypto/bcrypt"

	genutil "github.com/clintonveterinaryclinic/transcription-server/src/generated/cvc/transcription/util"
)

func HashPassword(password string) (string, error) {
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), config.GetServerConfig().PasswordHashCost)
	if err != nil {
		log.Error("Unable to hash password:")
		log.Error("%v", err)
		return "", err
	}
	return string(hashedPassword), nil
}

func PasswordAndHashAreEqual(password string, hashedPassword string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hashedPassword), []byte(password))
	return err == nil
}

// Should be called if we are trying to login, and the requested user does not exist.
func WasteTime() {
	HashPassword("adecentlylongstringthatwillbehashedtowastetimeifaloginfails")
}

// Checks that the password is within bounds and only has a-z, A-Z, 0-9, and the
// special characters on a US keyboard. Spaces are not allowed.
func GetPasswordProblem(cfg *config.ServerConfig, str string) *genutil.Problem {
	for _, char := range str {
		// In ASCII, ! to ~ is exactly the letters, numbers, and special characters
		if char < '!' || char > '~' {
			return makeInvalidInputProblem(genutil.Field_PASSWORD, "Can only contain a-z, A-Z, 0-9, and special characters, without spaces")
		}
	}
	return GetNormalFieldStrRangeProblem(genutil.Field_PASSWORD, str, cfg.PasswordMaxLen, cfg.PasswordMinLen, true)
}

// QuickInsecureHash is the SHA-256 of the string, as hex. Only for long random
// strings like session tokens, use HashPassword for passwords.
func QuickInsecureHash(str string) *string {
	hashed := sha256.Sum256([]byte(str))
	asString := hex.EncodeToString(hashed[:])
	return &asString
}
