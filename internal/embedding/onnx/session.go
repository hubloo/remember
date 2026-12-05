package onnx

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"

	ort "github.com/shota3506/onnxruntime-purego/onnxruntime"
)

// session runs the graph of a model on batches of token ids.
//
// The tests give the embedder a fake of their own, as the real one needs the runtime.
//
//mockery:generate: false
type session interface {
	// run returns the vector of each of rows texts, whose ids, padded to length, fill ids row by
	// row; mask is 1 for a token of the text, 0 for a pad.
	run(ids, mask []int64, rows, length int) ([][]float32, error)
	close()
}

// apiVersion is the version of the C API of ONNX Runtime the binding asks for: every library from
// 1.23 on serves it, its table of functions growing only at its end.
const apiVersion = 23

// The inputs every graph the server runs takes.
const (
	inputIDs  = "input_ids"
	inputMask = "attention_mask"
)

// loaded holds the libraries of ONNX Runtime loaded, by path, each with its environment: a
// library loaded without cgo is never unloaded, and the sessions of a process share one
// environment.
var loaded = struct {
	sync.Mutex
	runtimes map[string]*ortRuntime
}{runtimes: map[string]*ortRuntime{}}

type ortRuntime struct {
	runtime *ort.Runtime
	env     *ort.Env
}

// loadRuntime loads the library of ONNX Runtime at path, once per process, and refuses it unless
// it says it is of version: a library of another version serves the same C API with other code.
func loadRuntime(path, version string) (*ortRuntime, error) {
	loaded.Lock()
	defer loaded.Unlock()
	if r, ok := loaded.runtimes[path]; ok {
		return r, checkVersion(path, r.runtime.GetVersionString(), version)
	}
	rt, err := ort.NewRuntime(path, apiVersion)
	if err != nil {
		return nil, fmt.Errorf("load ONNX Runtime: %w", err)
	}
	if err := checkVersion(path, rt.GetVersionString(), version); err != nil {
		_ = rt.Close()
		return nil, err
	}
	// Errors alone: the runtime writes its log to the standard error of the server, and the server
	// logs what fails itself.
	env, err := rt.NewEnv("remember", ort.LoggingLevelError)
	if err != nil {
		return nil, fmt.Errorf("start ONNX Runtime: %w", err)
	}
	r := &ortRuntime{runtime: rt, env: env}
	loaded.runtimes[path] = r
	return r, nil
}

// checkVersion refuses the library at path, of version got, unless it is of version want.
func checkVersion(path, got, want string) error {
	if got != want {
		return fmt.Errorf("%w: %s is ONNX Runtime %s, not %s", errRuntimeVersion, path, got, want)
	}
	return nil
}

// errRuntimeVersion is returned for a library of ONNX Runtime of another version than the pinned
// one.
var errRuntimeVersion = errors.New("another version of ONNX Runtime")

// ortSession is a session of ONNX Runtime, called without cgo through purego.
type ortSession struct {
	runtime *ortRuntime
	session *ort.Session
	output  string
}

// openSession opens the graph at path on the library at library, of version version, run on
// threads threads, whose output named output holds the vectors.
func openSession(library, version, graph string, threads int, output string) (session, error) {
	rt, err := loadRuntime(library, version)
	if err != nil {
		return nil, err
	}
	s, err := rt.runtime.NewSession(rt.env, graph, &ort.SessionOptions{IntraOpNumThreads: threads})
	if err != nil {
		return nil, fmt.Errorf("open the model: %w", err)
	}
	inputs, outputs := s.InputNames(), s.OutputNames()
	if !slices.Contains(inputs, inputIDs) || !slices.Contains(inputs, inputMask) || !slices.Contains(outputs, output) {
		s.Close()
		return nil, fmt.Errorf("the model takes %v and gives %v, not %s and %s, giving %s", inputs, outputs, inputIDs, inputMask, output)
	}
	return &ortSession{runtime: rt, session: s, output: output}, nil
}

func (s *ortSession) run(ids, mask []int64, rows, length int) ([][]float32, error) {
	shape := []int64{int64(rows), int64(length)}
	idsValue, err := ort.NewTensorValue(s.runtime.runtime, ids, shape)
	if err != nil {
		return nil, fmt.Errorf("the tensor of the ids: %w", err)
	}
	defer idsValue.Close()
	maskValue, err := ort.NewTensorValue(s.runtime.runtime, mask, shape)
	if err != nil {
		return nil, fmt.Errorf("the tensor of the mask: %w", err)
	}
	defer maskValue.Close()
	outputs, err := s.session.Run(context.Background(), map[string]*ort.Value{inputIDs: idsValue, inputMask: maskValue}, ort.WithOutputNames(s.output))
	// The runtime reads ids and mask where they are, until Run returns.
	runtime.KeepAlive(ids)
	runtime.KeepAlive(mask)
	if err != nil {
		return nil, fmt.Errorf("run the model: %w", err)
	}
	out := outputs[s.output]
	defer out.Close()
	data, dims, err := ort.GetTensorData[float32](out)
	if err != nil {
		return nil, fmt.Errorf("read the vectors: %w", err)
	}
	if len(dims) != 2 || dims[0] != int64(rows) {
		return nil, fmt.Errorf("the model gave vectors of shape %v for %d texts", dims, rows)
	}
	vectors := make([][]float32, rows)
	for r := range vectors {
		vectors[r] = data[r*int(dims[1]) : (r+1)*int(dims[1]) : (r+1)*int(dims[1])]
	}
	return vectors, nil
}

func (s *ortSession) close() {
	s.session.Close()
}
