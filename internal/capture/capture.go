// Package capture is what a machine keeps of a turn until the server has it: the secret filter that
// removes what must never leave the machine, the trimming of the long inputs and outputs of tools,
// and the queue of each session.
package capture

// SecretFilter removes the secrets it recognizes from what a turn holds, before anything of it is
// queued: a secret it recognizes never leaves the machine.
type SecretFilter interface {
	// Redact returns text with each secret it recognizes replaced by the Marker of its family,
	// never by anything derived from the secret.
	Redact(text string) string
	// NamesSecretFile reports whether input, the input of a tool, names a file every value of
	// which is a secret, such as a .env file or a private key, or runs a command that prints
	// secrets, such as kubectl get secret: what the tool read or wrote of it is dropped rather
	// than redacted, since no name tells its secrets from the rest.
	NamesSecretFile(input string) bool
}

// DroppedOutput replaces the output of a tool whose input names a secret file.
const DroppedOutput = "[dropped the output of a tool that read a secret file]"

// Marker is what replaces a secret of family, such as "github token": the family alone, so that
// the journal can say a secret was there without anything of it reaching the server.
func Marker(family string) string {
	return markerStart + family + "]"
}

// markerStart starts every Marker.
const markerStart = "[redacted "
