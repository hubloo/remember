package patterns_test

import "testing"

func TestRedactCookies(t *testing.T) {
	session, csrf := "f4k3S3ss10nV4lu3", "f4k3Csrf0123abcd"
	runLeaks(t, []leak{
		{"a cookie header", "> Cookie: session=" + session + "; theme=dark", session},
		{"the second cookie of a header", "Cookie: theme=dark; csrftoken=" + csrf, csrf},
		{"a cookie header in json", `{"headers": {"cookie": "sid=` + session + `"}}`, session},
		{"the cookies curl sends", `curl -b "sid=` + session + `; csrftoken=` + csrf + `" https://example.com`, session},
		{"a cookie curl sends unquoted", "curl --cookie sid=" + session + " https://example.com", session},
		{"a cookies file", "# Netscape HTTP Cookie File\n.example.com\tTRUE\t/\tTRUE\t1767225600\tsid\t" + session + "\n", session},
		{"an http only line of a cookies file", "#HttpOnly_.example.com\tTRUE\t/\tFALSE\t0\tsid\t" + session, session},
	})
	runRedacts(t, []redacts{
		{
			"the attributes of a set-cookie header",
			"< Set-Cookie: sid=" + session + "; Path=/; Domain=example.com; Expires=Wed, 21 Oct 2026 07:28:00 GMT; HttpOnly; SameSite=Lax; Secure; Max-Age=3600",
			"< Set-Cookie: sid=[redacted cookie]; Path=/; Domain=example.com; Expires=Wed, 21 Oct 2026 07:28:00 GMT; HttpOnly; SameSite=Lax; Secure; Max-Age=3600",
		},
		{"a file of cookies curl reads", "curl -b cookies.txt https://example.com", "curl -b cookies.txt https://example.com"},
		{"code that reads a cookie", "cookie = request.cookies.get(\"sid\")", "cookie = request.cookies.get(\"sid\")"},
		{"a variable", `curl -b "sid=$SESSION" https://example.com`, `curl -b "sid=$SESSION" https://example.com`},
	})
}
