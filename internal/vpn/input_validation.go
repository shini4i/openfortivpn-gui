package vpn

import (
	"errors"
	"regexp"
	"strings"
)

// otpFormat matches valid one-time passwords: 4-64 alphanumeric characters.
// Most authenticators produce 6-digit codes, but FortiToken hardware, SMS
// tokens and YubiKeys can be longer and alphanumeric. openfortivpn holds at
// most 64 characters (OTP_SIZE).
var otpFormat = regexp.MustCompile(`^[A-Za-z0-9]{4,64}$`)

// maxPasswordLength bounds the password written to openfortivpn's stdin. It
// keeps the credential payload far below the 64 KiB pipe buffer, so a write
// to a process that stopped reading cannot block.
const maxPasswordLength = 1024

// ValidOTP reports whether otp is a well-formed one-time password.
func ValidOTP(otp string) bool {
	return otpFormat.MatchString(otp)
}

// ValidPassword reports whether password is non-empty and fits on one line of
// openfortivpn's stdin within maxPasswordLength.
func ValidPassword(password string) bool {
	return password != "" && len(password) <= maxPasswordLength &&
		!strings.ContainsAny(password, "\r\n\x00")
}

// validateCredentials checks the credentials for openfortivpn's line-based
// stdin: a line break, carriage return or NUL would split them into extra
// input lines. An empty password or OTP means "not supplied". The returned
// error names the malformed credential, never its value.
func validateCredentials(opts *ConnectOptions) error {
	if opts.Password != "" && !ValidPassword(opts.Password) {
		return errors.New("invalid password")
	}
	if opts.OTP != "" && !ValidOTP(opts.OTP) {
		return errors.New("invalid one-time password")
	}
	return nil
}
