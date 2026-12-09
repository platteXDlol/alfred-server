package httpapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/platteXDlol/alfred-server/internal/auth"
)

const sessionCookie = "alfred_session"

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type me struct {
	Username string `json:"username"`
}

type sessionKey struct{}

// session is what requireSession stores in the request context.
type session struct {
	token, username string
}

// requireSession answers 401 unless the request carries a valid session cookie,
// and renews the cookie when the session was extended.
func (a *server) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Not logged in.")
			return
		}
		username, refreshed, err := a.auth.Session(r.Context(), c.Value)
		if errors.Is(err, auth.ErrNoSession) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "Not logged in.")
			return
		}
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if refreshed {
			setSessionCookie(w, r, c.Value)
		}
		ctx := context.WithValue(r.Context(), sessionKey{}, session{token: c.Value, username: username})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func currentSession(r *http.Request) session {
	s, _ := r.Context().Value(sessionKey{}).(session)
	return s
}

func (a *server) getSetup(w http.ResponseWriter, r *http.Request) {
	required, err := a.auth.SetupRequired(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"setupRequired": required})
}

func (a *server) postSetup(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	fields := map[string]string{}
	if n := utf8.RuneCountInString(in.Username); n < 1 || n > 64 {
		fields["username"] = "Must be 1 to 64 characters."
	}
	if msg := checkNewPassword(in.Password); msg != "" {
		fields["password"] = msg
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	token, err := a.auth.Setup(r.Context(), in.Username, in.Password)
	if errors.Is(err, auth.ErrSetupDone) {
		writeError(w, http.StatusConflict, "setup_done", "Setup is already done. Log in instead.")
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusCreated, me{Username: in.Username})
}

func (a *server) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !a.limiter.Allowed(ip) {
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "Too many failed logins. Try again in 15 minutes.")
		return
	}
	var in credentials
	if !decodeJSON(w, r, &in) {
		return
	}
	token, err := a.auth.Login(r.Context(), in.Username, in.Password)
	if errors.Is(err, auth.ErrInvalidCredentials) {
		a.limiter.Fail(ip)
		writeError(w, http.StatusUnauthorized, "unauthorized", "Wrong username or password.")
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	a.limiter.Reset(ip)
	setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, me{Username: strings.TrimSpace(in.Username)})
}

func (a *server) logout(w http.ResponseWriter, r *http.Request) {
	if err := a.auth.Logout(r.Context(), currentSession(r).token); err != nil {
		writeInternal(w, r, err)
		return
	}
	setCookie(w, r, "", -1) // deletes the cookie
	w.WriteHeader(http.StatusNoContent)
}

func (a *server) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, me{Username: currentSession(r).username})
}

func (a *server) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if msg := checkNewPassword(in.NewPassword); msg != "" {
		writeFieldErrors(w, map[string]string{"newPassword": msg})
		return
	}
	err := a.auth.ChangePassword(r.Context(), currentSession(r).token, in.CurrentPassword, in.NewPassword)
	if errors.Is(err, auth.ErrWrongPassword) {
		// 400, not 401: the session is fine, and a 401 would make the dashboard log out.
		writeFieldErrors(w, map[string]string{"currentPassword": "Wrong password."})
		return
	}
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkNewPassword returns a message if password is too short, else "".
func checkNewPassword(password string) string {
	if utf8.RuneCountInString(password) < auth.MinPasswordLength {
		return "Must be at least 10 characters."
	}
	return ""
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	setCookie(w, r, token, int(auth.SessionTTL.Seconds()))
}

func setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	// Secure only over HTTPS: browsers drop Secure cookies on plain HTTP (e.g. http://<lan-ip>:8080).
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is set whenever the client uses HTTPS
		Name:     sessionCookie,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   isHTTPS(r),
	})
}

// isHTTPS reports whether the client used HTTPS, directly or via a TLS-terminating proxy.
// Trusting the header is safe here: a forged value only adds the Secure flag.
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
