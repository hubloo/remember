package download_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/download"
)

func TestValidate(t *testing.T) {
	pin := download.Pin{Size: 3, SHA256: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}
	valid := download.Artifact{Path: "models/tiny/model.bin", URL: "https://example.com/model.bin", Pin: pin}
	require.NoError(t, valid.Validate())
	inZip := valid
	inZip.Zip = &download.Zip{Pin: pin, Entry: "runtimes/lib.dylib"}
	require.NoError(t, inZip.Validate())

	cases := map[string]func(a *download.Artifact){
		"no path":               func(a *download.Artifact) { a.Path = "" },
		"the folder itself":     func(a *download.Artifact) { a.Path = "." },
		"an absolute path":      func(a *download.Artifact) { a.Path = "/models/model.bin" },
		"a path outside":        func(a *download.Artifact) { a.Path = "../model.bin" },
		"a path not clean":      func(a *download.Artifact) { a.Path = "models//model.bin" },
		"a folder":              func(a *download.Artifact) { a.Path = "models/" },
		"a plain http url":      func(a *download.Artifact) { a.URL = "http://example.com/model.bin" },
		"a url without host":    func(a *download.Artifact) { a.URL = "https:///model.bin" },
		"a url that is not one": func(a *download.Artifact) { a.URL = "https://example.com/%zz" },
		"no size":               func(a *download.Artifact) { a.Pin.Size = 0 },
		"a checksum not in hex": func(a *download.Artifact) { a.Pin.SHA256 = "not hexadecimal" },
		"a checksum too short":  func(a *download.Artifact) { a.Pin.SHA256 = "ba7816bf" },
		"a checksum in uppercase": func(a *download.Artifact) {
			a.Pin.SHA256 = "BA7816BF8F01CFEA414140DE5DAE2223B00361A396177A9CB410FF61F20015AD"
		},
		"a zip without entry": func(a *download.Artifact) { a.Zip = &download.Zip{Pin: pin} },
		"a zip without pin":   func(a *download.Artifact) { a.Zip = &download.Zip{Entry: "lib.dylib"} },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			a := valid
			change(&a)
			require.ErrorIs(t, a.Validate(), download.ErrInvalidArtifact)
		})
	}
}
