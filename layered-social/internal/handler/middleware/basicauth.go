package middleware

import (
	"encoding/base64"
	"net/http"
	"strings"

	"layered-social/internal/apperr"
	"layered-social/internal/response"
)

// RequireBasicAuth guards operational endpoints (e.g. /debug/vars) —
// nothing user-facing uses it.
func RequireBasicAuth(username, pass string, logger response.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := r.Header.Get("Authorization")
			parts := strings.SplitN(header, " ", 2)
			if len(parts) != 2 || parts[0] != "Basic" {
				unauthorizedBasic(w, r, logger)
				return
			}

			decoded, err := base64.StdEncoding.DecodeString(parts[1])
			if err != nil {
				unauthorizedBasic(w, r, logger)
				return
			}

			creds := strings.SplitN(string(decoded), ":", 2)
			if len(creds) != 2 || creds[0] != username || creds[1] != pass {
				unauthorizedBasic(w, r, logger)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func unauthorizedBasic(w http.ResponseWriter, r *http.Request, logger response.Logger) {
	w.Header().Set("WWW-Authenticate", `Basic realm="restricted", charset="UTF-8"`)
	response.WriteError(logger, w, r, apperr.Unauthorized("invalid credentials", nil))
}
