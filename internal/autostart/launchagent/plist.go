package launchagent

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"

	"github.com/hubloo/remember/internal/autostart"
)

// Label names the job of the server to launchd, in the reverse DNS of the organization that
// publishes remember.
const Label = "io.github.hubloo.remember"

// throttle is the least time launchd lets pass between two starts of the server, in seconds.
// launchd waits 10 by default: a server that fails at start, its configuration refused or its
// port taken, would fill its log with a start every 10 seconds, where 30 still brings back a
// server that crashed within half a minute.
const throttle = 30

const header = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
`

// encode writes the property list of the job of server: `<Program> serve` with its environment,
// run at load and again whenever it exits with an error, at most once every throttle seconds, its
// stdout and its stderr appended to its log. A server that exits cleanly, asked to stop, stays
// stopped. A job of the background domain of the account is marked for the background session,
// the one it is loaded in, where a LaunchAgent is for the graphical session otherwise.
func encode(server autostart.Server, background bool) []byte {
	var b bytes.Buffer
	b.WriteString(header)
	key(&b, 1, "Label")
	str(&b, 1, Label)
	key(&b, 1, "ProgramArguments")
	b.WriteString("\t<array>\n")
	str(&b, 2, server.Program)
	str(&b, 2, "serve")
	b.WriteString("\t</array>\n")
	key(&b, 1, "EnvironmentVariables")
	b.WriteString("\t<dict>\n")
	env := server.Environment()
	for _, name := range slices.Sorted(maps.Keys(env)) {
		key(&b, 2, name)
		str(&b, 2, env[name])
	}
	b.WriteString("\t</dict>\n")
	key(&b, 1, "StandardOutPath")
	str(&b, 1, server.Log())
	key(&b, 1, "StandardErrorPath")
	str(&b, 1, server.Log())
	key(&b, 1, "RunAtLoad")
	b.WriteString("\t<true/>\n")
	key(&b, 1, "KeepAlive")
	b.WriteString("\t<dict>\n")
	key(&b, 2, "SuccessfulExit")
	b.WriteString("\t\t<false/>\n")
	b.WriteString("\t</dict>\n")
	key(&b, 1, "ThrottleInterval")
	element(&b, 1, "integer", strconv.Itoa(throttle))
	// The server is in the path of each message of an agent, its recall and its embeddings: launchd
	// gives an interactive job the resources of an app, where it holds back a background one.
	key(&b, 1, "ProcessType")
	str(&b, 1, "Interactive")
	if background {
		key(&b, 1, "LimitLoadToSessionType")
		str(&b, 1, "Background")
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes()
}

func key(b *bytes.Buffer, depth int, name string) {
	element(b, depth, "key", name)
}

func str(b *bytes.Buffer, depth int, value string) {
	element(b, depth, "string", value)
}

func element(b *bytes.Buffer, depth int, name, text string) {
	for range depth {
		b.WriteByte('\t')
	}
	b.WriteString("<" + name + ">")
	// Writing to a bytes.Buffer never fails.
	_ = xml.EscapeText(b, []byte(text))
	b.WriteString("</" + name + ">\n")
}

// decode reads back the server of a property list encode wrote, or of any job that runs a program
// with string arguments and string variables, as one edited by hand.
func decode(data []byte) (autostart.Server, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	var root any
	for root == nil {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return autostart.Server{}, fmt.Errorf("%w: parse the property list", autostart.ErrMalformed)
		}
		if start, ok := tok.(xml.StartElement); ok && start.Name.Local == "dict" {
			if root, err = value(d, start); err != nil {
				return autostart.Server{}, err
			}
		}
	}
	top, ok := root.(map[string]any)
	if !ok {
		return autostart.Server{}, fmt.Errorf("%w: no dictionary in the property list", autostart.ErrMalformed)
	}
	arguments, _ := top["ProgramArguments"].([]any)
	program, _ := top["Program"].(string)
	if program == "" && len(arguments) > 0 {
		program, _ = arguments[0].(string)
	}
	if program == "" {
		return autostart.Server{}, fmt.Errorf("%w: a job without a program", autostart.ErrMalformed)
	}
	env := map[string]string{}
	variables, _ := top["EnvironmentVariables"].(map[string]any)
	for name, v := range variables {
		text, ok := v.(string)
		if !ok {
			return autostart.Server{}, fmt.Errorf("%w: the variable %s is not a string", autostart.ErrMalformed, name)
		}
		env[name] = text
	}
	return autostart.ServerOf(program, env), nil
}

// value reads the value start opens: a dict as a map, an array as a slice, a string or a key as a
// string, true and false as a bool, anything else as its text.
func value(d *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "dict":
		dict := map[string]any{}
		var name string
		haveName := false
		err := children(d, func(child xml.StartElement) error {
			v, err := value(d, child)
			if err != nil {
				return err
			}
			if child.Name.Local == "key" {
				name, haveName = v.(string), true
				return nil
			}
			if !haveName {
				return fmt.Errorf("%w: a value without a key", autostart.ErrMalformed)
			}
			dict[name], haveName = v, false
			return nil
		})
		return dict, err
	case "array":
		var array []any
		err := children(d, func(child xml.StartElement) error {
			v, err := value(d, child)
			array = append(array, v)
			return err
		})
		return array, err
	case "true", "false":
		if err := d.Skip(); err != nil {
			return nil, fmt.Errorf("%w: parse the property list", autostart.ErrMalformed)
		}
		return start.Name.Local == "true", nil
	default:
		var text string
		if err := d.DecodeElement(&text, &start); err != nil {
			return nil, fmt.Errorf("%w: parse the property list", autostart.ErrMalformed)
		}
		return text, nil
	}
}

// children calls each for every element inside the one just opened, until it closes.
func children(d *xml.Decoder, each func(xml.StartElement) error) error {
	for {
		tok, err := d.Token()
		if err != nil {
			return fmt.Errorf("%w: parse the property list", autostart.ErrMalformed)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if err := each(t); err != nil {
				return err
			}
		case xml.EndElement:
			return nil
		}
	}
}
