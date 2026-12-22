package util

import (
	"github.com/clintonveterinaryclinic/transcription-server/src/config"
	"github.com/clintonveterinaryclinic/transcription-server/src/log"
	"golang.org/x/crypto/bcrypt"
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
