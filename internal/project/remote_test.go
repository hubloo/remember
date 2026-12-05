package project_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/project"
)

func TestOfRemote(t *testing.T) {
	t.Parallel()
	goProject := project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	cases := map[string]struct {
		raw  string
		want project.Project
	}{
		"https":                       {"https://github.com/golang/go.git", goProject},
		"https without suffix":        {"https://github.com/golang/go", goProject},
		"https with a trailing slash": {"https://github.com/golang/go/", goProject},
		"https suffix and slash":      {"https://github.com/golang/go.git/", goProject},
		"http":                        {"http://github.com/golang/go.git", goProject},
		"scp form":                    {"git@github.com:golang/go.git", goProject},
		"scp form without suffix":     {"git@github.com:golang/go", goProject},
		"scp form without user":       {"github.com:golang/go.git", goProject},
		"scp form with a slash":       {"git@github.com:/golang/go.git", goProject},
		"ssh":                         {"ssh://git@github.com/golang/go.git", goProject},
		"ssh with a port":             {"ssh://git@github.com:22/golang/go", goProject},
		"git protocol":                {"git://github.com/golang/go.git", goProject},
		"git+ssh":                     {"git+ssh://git@github.com/golang/go.git", goProject},
		"ssh+git":                     {"ssh+git://git@github.com/golang/go.git", goProject},
		"scheme in upper case":        {"HTTPS://github.com/golang/go", goProject},
		"surrounding spaces":          {"  git@github.com:golang/go.git\n", goProject},
		"dot segments":                {"https://github.com/golang/../golang/./go.git", goProject},

		"credentials dropped":            {"https://user:secret@github.com/golang/go.git", goProject},
		"token dropped":                  {"https://oauth2:token@github.com/golang/go", goProject},
		"user dropped":                   {"https://user@github.com/golang/go", goProject},
		"credentials net/url refuses":    {"https://user:p%zz@github.com:443/golang/go.git", goProject},
		"query net/url refuses":          {"https://user:p%zz@github.com/golang/go.git?ref=main#readme", goProject},
		"fragment net/url refuses":       {"https://user:p%zz@github.com/golang/go#readme", goProject},
		"query":                          {"https://github.com/golang/go.git?ref=main", goProject},
		"suffix in upper case on github": {"https://github.com/golang/go.GIT", goProject},
		"suffix in any case on github":   {"git@github.com:Golang/Go.Git", goProject},
		"github ignores case":            {"https://GitHub.com/Golang/Go", goProject},
		"ssh of github on port 443":      {"ssh://git@ssh.github.com:443/golang/go.git", goProject},
		"ssh of github in upper case":    {"ssh://git@SSH.GitHub.com:443/Golang/Go.git", goProject},
		"github ignores case in scp":     {"git@GITHUB.COM:Golang/Go.git", goProject},
		"https with a port":              {"https://github.com:443/golang/go.git", goProject},
		"ssh with a port and a password": {"ssh://git:secret@github.com:2222/golang/go.git", goProject},

		"kubernetes": {
			"git@github.com:kubernetes/kubernetes.git",
			project.Project{Key: "github.com/kubernetes/kubernetes", Organization: "github.com/kubernetes", Name: "kubernetes"},
		},
		"nested groups": {
			"https://gitlab.com/gitlab-org/api/client-go.git",
			project.Project{Key: "gitlab.com/gitlab-org/api/client-go", Organization: "gitlab.com/gitlab-org", Name: "client-go"},
		},
		"nested groups in scp form, gitlab ignores case": {
			"git@gitlab.com:GitLab-org/API/Client-Go.git",
			project.Project{Key: "gitlab.com/gitlab-org/api/client-go", Organization: "gitlab.com/gitlab-org", Name: "client-go"},
		},
		"another host keeps the case of its path": {
			"https://Git.Example.com/Team/Tool.git",
			project.Project{Key: "git.example.com/Team/Tool", Organization: "git.example.com/Team", Name: "Tool"},
		},
		"ssh of gitlab on port 443": {
			"ssh://git@altssh.gitlab.com:443/gitlab-org/api/client-go.git",
			project.Project{Key: "gitlab.com/gitlab-org/api/client-go", Organization: "gitlab.com/gitlab-org", Name: "client-go"},
		},
		"an ssh alias stays as written": {
			"git@github-work:golang/go.git",
			project.Project{Key: "github-work/golang/go", Organization: "github-work/golang", Name: "go"},
		},
		"another host keeps a suffix in another case": {
			"https://git.example.com/team/tool.GIT",
			project.Project{Key: "git.example.com/team/tool.GIT", Organization: "git.example.com/team", Name: "tool.GIT"},
		},
		"another host, ssh with a port": {
			"ssh://git@git.example.com:7999/team/tool.git",
			project.Project{Key: "git.example.com/team/tool", Organization: "git.example.com/team", Name: "tool"},
		},
		"a path of one segment has no organization": {
			"git@gitserver:tool.git",
			project.Project{Key: "gitserver/tool", Name: "tool"},
		},
		"single label host": {
			"git@gitserver:team/tool.git",
			project.Project{Key: "gitserver/team/tool", Organization: "gitserver/team", Name: "tool"},
		},
		"underscore in an ssh alias": {
			"git@github_work:team/tool.git",
			project.Project{Key: "github_work/team/tool", Organization: "github_work/team", Name: "tool"},
		},
		"ipv6 url": {
			"ssh://git@[2001:db8::1]:22/team/tool.git",
			project.Project{Key: "[2001:db8::1]/team/tool", Organization: "[2001:db8::1]/team", Name: "tool"},
		},
		"ipv6 scp form": {
			"git@[2001:db8::1]:team/tool.git",
			project.Project{Key: "[2001:db8::1]/team/tool", Organization: "[2001:db8::1]/team", Name: "tool"},
		},
		"ipv6 without user": {
			"[::1]:team/tool",
			project.Project{Key: "[::1]/team/tool", Organization: "[::1]/team", Name: "tool"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, ok := project.OfRemote(tc.raw)

			assert.True(t, ok)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestOfRemoteRefusesWhatNamesNoRepositoryOnAServer(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"empty":                   "",
		"blank":                   "   ",
		"host only":               "https://github.com",
		"host and a slash":        "https://github.com/",
		"no repository":           "git@github.com:",
		"only a suffix":           "git@github.com:.git",
		"relative path":           "../go.git",
		"absolute local path":     "/srv/git/go.git",
		"local path with a colon": "./dir:x/go",
		"file url":                "file:///srv/git/go.git",
		"remote helper":           "ext::sh -c touch% /tmp/x",
		"remote helper with url":  "fd::17/golang/go",
		"unknown scheme":          "foo://github.com/golang/go",
		"colon first is no host":  ":golang/go",
		"user only before colon":  "git@:golang/go",
		"odd host":                "git@evil$(x):golang/go",
		"odd host in a url":       "https://ev il.com/golang/go",
		"space in the path":       "https://github.com/golang/go tools",
		"newline in the path":     "https://github.com/golang/g%0Ao",
		"bad ipv6":                "git@[nothost]:team/tool",
		"ipv6 with a zone":        "git@[fe80::1%en0]:team/tool",
		"bracket without its end": "git@[2001:db8::1:team/tool",
		"ipv4 in brackets":        "git@[10.0.0.1]:team/tool",
		"bracket after a path":    "./a/[::1]:team/tool",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, ok := project.OfRemote(raw)

			assert.False(t, ok)
			assert.True(t, got.IsZero())
		})
	}
}
