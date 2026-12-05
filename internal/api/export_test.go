package api

// Registry finds the code of the errors of the routes.
type Registry = registry

// NewRegistry returns the registry of codes and of the API's own.
func NewRegistry(codes []ErrorCode) (Registry, error) {
	return newRegistry(codes)
}

// Find returns the code and the sentence of the answer to err, found false when no sentinel of its
// chain has a code.
func (r Registry) Find(err error) (code Code, sentence string, found bool) {
	c, ok := r.find(err)
	if !ok {
		return "", "", false
	}
	return c.Code, c.sentence(err), true
}
