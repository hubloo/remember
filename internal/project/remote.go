package project

import (
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// caseless are the hosts whose owners and repositories ignore case: GitHub and GitLab take
// Golang/Go and golang/go for one repository, so a project there is all in lower case, its key,
// its organization and its name, however the URL of a checkout writes it. Any other server keeps
// the case of its paths, since it may tell them apart.
var caseless = map[string]bool{"github.com": true, "gitlab.com": true}

// canonicalHosts are the hosts GitHub and GitLab serve ssh on port 443 from, for the networks that
// let nothing else out, each with the host of the same repositories: a clone through either is
// one project. An alias of the ssh configuration of a person, which may stand for any host, is
// left as written.
var canonicalHosts = map[string]string{"ssh.github.com": "github.com", "altssh.gitlab.com": "gitlab.com"}

// hostingSchemes are the schemes of the URLs git reaches a server with.
var hostingSchemes = map[string]bool{
	"https": true, "http": true, "ssh": true, "git": true, "git+ssh": true, "ssh+git": true,
}

// remoteHelper is the <transport>::<address> form git hands to a remote helper, such as ext::,
// which runs a command rather than naming a server.
var remoteHelper = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+.-]*::`)

// hostName is a DNS name, or the single label of a host of the local network or of an ssh alias,
// which may hold underscores.
var hostName = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?)*$`)

// OfRemote returns the project of the repository a git remote URL names on a server, the same for
// every form of the URL: its key is host/owner/repo, the host in lower case, without user,
// password, port, scheme or .git suffix, the whole in lower case on the hosts that ignore case
// (GitHub, GitLab), where the suffix is dropped in any case too. The hosts of their ssh on port 443
// are theirs. The credentials of the URL never reach the project.
//
// The forms that name a server are a URL of scheme https, http, ssh, git, git+ssh or ssh+git, and
// the [user@]host:path form of ssh; the host is a DNS name, a single label (an ssh alias,
// underscores allowed) or an IPv6 address in brackets, kept in its brackets. Anything else gives
// false: a local path, a file:// URL, a remote helper such as ext::, another scheme, a host of
// other characters, a URL without a repository path, or a path that holds a space or a control
// character.
func OfRemote(raw string) (Project, bool) {
	host, repoPath, ok := parseRemote(raw)
	if !ok {
		return Project{}, false
	}
	host = strings.ToLower(host)
	if canonical, ok := canonicalHosts[host]; ok {
		host = canonical
	}
	if caseless[host] {
		repoPath = strings.ToLower(repoPath)
	}
	segments, ok := repository(repoPath)
	if !ok {
		return Project{}, false
	}
	p := Project{Key: host + "/" + strings.Join(segments, "/"), Name: segments[len(segments)-1]}
	if len(segments) > 1 {
		p.Organization = host + "/" + segments[0]
	}
	return p, true
}

// parseRemote returns the host and the repository path of a remote URL on a server, as written,
// and false for anything else.
func parseRemote(raw string) (host, repoPath string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || remoteHelper.MatchString(raw) {
		return "", "", false
	}
	if scheme, _, found := strings.Cut(raw, "://"); found {
		if !hostingSchemes[strings.ToLower(scheme)] {
			return "", "", false
		}
		host, repoPath = splitURL(raw)
	} else if host, repoPath, ok = scpLike(raw); !ok {
		return "", "", false
	}
	if ip, isIP := strings.CutPrefix(host, "["); isIP {
		if ip, ok = strings.CutSuffix(ip, "]"); !ok || !isIPv6(ip) {
			return "", "", false
		}
	} else if !hostName.MatchString(host) {
		return "", "", false
	}
	return host, repoPath, true
}

// isIPv6 tells whether s is an IPv6 address, without a zone.
func isIPv6(s string) bool {
	addr, err := netip.ParseAddr(s)
	return err == nil && addr.Is6() && addr.Zone() == ""
}

// splitURL returns the host and the path of a URL with a scheme.
func splitURL(raw string) (host, repoPath string) {
	u, err := url.Parse(raw)
	if err != nil {
		// The credentials of a URL git accepts but net/url refuses never reach the project.
		return stripUserinfo(raw)
	}
	host = u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host, u.Path
}

// stripUserinfo returns the host and the path of a URL net/url refuses, without its credentials,
// its port, its query and its fragment.
func stripUserinfo(raw string) (host, repoPath string) {
	_, rest, _ := strings.Cut(raw, "://")
	authority, tail, _ := strings.Cut(rest, "/")
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		authority = authority[at+1:]
	}
	host, _, _ = strings.Cut(authority, ":")
	if end := strings.IndexAny(tail, "?#"); end >= 0 {
		tail = tail[:end]
	}
	return host, tail
}

// scpLike splits the [user@]host:path form ssh accepts, which git tells apart from a local path
// by a colon before any slash.
func scpLike(raw string) (host, repoPath string, ok bool) {
	// An IPv6 host is in brackets, its colons inside them.
	if open := strings.Index(raw, "["); open >= 0 && !strings.Contains(raw[:open], "/") &&
		!strings.Contains(raw[:open], ":") {
		end := strings.Index(raw, "]:")
		if end < open {
			return "", "", false
		}
		return raw[open : end+1], raw[end+2:], true
	}
	colon := strings.Index(raw, ":")
	if colon <= 0 {
		return "", "", false
	}
	if slash := strings.Index(raw, "/"); slash >= 0 && slash < colon {
		return "", "", false
	}
	host = raw[:colon]
	if at := strings.LastIndex(host, "@"); at >= 0 {
		host = host[at+1:]
	}
	return host, raw[colon+1:], host != ""
}

// repository returns the segments of the path of a repository, without its dot segments, its
// slashes at either end and its .git suffix, and false for a path that names no repository.
func repository(repoPath string) ([]string, bool) {
	repoPath = strings.TrimSuffix(path.Clean("/"+repoPath), ".git")
	repoPath = strings.Trim(repoPath, "/")
	if repoPath == "" || strings.ContainsFunc(repoPath, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return nil, false
	}
	return strings.Split(repoPath, "/"), true
}
