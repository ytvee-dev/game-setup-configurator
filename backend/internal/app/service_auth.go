package app

import (
	"crypto/sha256"
	"crypto/subtle"
	"strings"

	"github.com/pocketbase/pocketbase/core"
)

func requireServiceToken(secret string) func(*core.RequestEvent) error {
	secretHash := sha256.Sum256([]byte(secret))
	return func(event *core.RequestEvent) error {
		headers := event.Request.Header.Values("Authorization")
		if secret != "" && len(headers) == 1 {
			scheme, token, found := strings.Cut(headers[0], " ")
			if found && strings.EqualFold(scheme, "Bearer") && token != "" {
				tokenHash := sha256.Sum256([]byte(token))
				if subtle.ConstantTimeCompare(secretHash[:], tokenHash[:]) == 1 {
					return event.Next()
				}
			}
		}

		event.Response.Header().Set("WWW-Authenticate", "Bearer")
		return event.UnauthorizedError("Service authorization required.", nil)
	}
}
