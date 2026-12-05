package jobs

import (
	"fmt"
	"reflect"
	"time"

	"go.uber.org/fx"
)

// works is the group of Fx the works join, each with how the runner runs it.
const works = `group:"jobs.works"`

// defaultDeadline is how long the runner lets an item run by default.
const defaultDeadline = 15 * time.Minute

// registration is a Work, how many of its items the runner runs at once, and how long it lets one
// run.
type registration struct {
	work     Work
	workers  int
	deadline time.Duration
}

// Option sets how the runner runs a work.
type Option func(*registration)

// Workers has the runner run n items of the work at once; it runs one by default. It panics when
// n is below one, a mistake of the wiring of the server.
func Workers(n int) Option {
	if n < 1 {
		panic(fmt.Sprintf("jobs: a work needs one worker at least, not %d", n))
	}
	return func(r *registration) { r.workers = n }
}

// Deadline has the runner cancel the context of an item of the work that runs for longer than d,
// and count it as a failure; it lets an item run for 15 minutes by default. A Run that goes on
// past the end of its context holds its worker until it returns. It panics when d is not above
// zero, a mistake of the wiring of the server.
func Deadline(d time.Duration) Option {
	if d <= 0 {
		panic(fmt.Sprintf("jobs: a work needs a deadline above zero, not %s", d))
	}
	return func(r *registration) { r.deadline = d }
}

var (
	workType  = reflect.TypeFor[Work]()
	errorType = reflect.TypeFor[error]()
)

// AsWork wraps constructor, which returns a Work and maybe an error, so that the runner of Module
// runs the Work it returns, as opts say:
//
//	fx.Provide(jobs.AsWork(newWriter, jobs.Workers(3)))
//
// The wrapper takes the parameters of constructor, so that Fx gives it what constructor needs. It
// panics when constructor is not such a function, a mistake of the wiring of the server.
func AsWork(constructor any, opts ...Option) any {
	fn := reflect.ValueOf(constructor)
	ft := fn.Type()
	if ft.Kind() != reflect.Func || ft.NumOut() < 1 || ft.NumOut() > 2 || !ft.Out(0).Implements(workType) ||
		ft.NumOut() == 2 && ft.Out(1) != errorType {
		panic(fmt.Sprintf("jobs: AsWork takes a function that returns a Work, and maybe an error, not %s", ft))
	}
	in := make([]reflect.Type, ft.NumIn())
	for i := range in {
		in[i] = ft.In(i)
	}
	out := []reflect.Type{reflect.TypeFor[registration]()}
	if ft.NumOut() == 2 {
		out = append(out, errorType)
	}
	wrapper := reflect.MakeFunc(reflect.FuncOf(in, out, ft.IsVariadic()), func(args []reflect.Value) []reflect.Value {
		var made []reflect.Value
		if ft.IsVariadic() {
			made = fn.CallSlice(args)
		} else {
			made = fn.Call(args)
		}
		var r registration
		if w, ok := made[0].Interface().(Work); ok {
			r = register(w, opts)
		}
		results := []reflect.Value{reflect.ValueOf(r)}
		if len(made) == 2 {
			results = append(results, made[1])
		}
		return results
	})
	return fx.Annotate(wrapper.Interface(), fx.ResultTags(works))
}

// register returns the registration of w, as opts say.
func register(w Work, opts []Option) registration {
	r := registration{work: w, workers: 1, deadline: defaultDeadline}
	for _, opt := range opts {
		opt(&r)
	}
	return r
}
