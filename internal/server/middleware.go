package server

import "net/http"

// withSecurityHeaders: no cookies, no third-party scripts, no inline
// scripts or event handlers — all executable JS lives in /static/js and
// is loaded by <script src>, so script-src 'self' needs no 'unsafe-inline'.
// The <script id="ektevalgomat-data" type="application/json"> block is a
// non-executable JSON data block and is unaffected by script-src. Forms
// may target only this origin: /utforsk has a read-only GET search form,
// and there are no POST routes or writes. form-action 'none' silently
// blocked that search.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		// Cloudflare terminates TLS in front of us; HSTS is set at the edge.
		next.ServeHTTP(w, r)
	})
}
