package ledgerdoc

import (
	"errors"
	"fmt"
	"io"
)

// Refusal is a command that cannot go on; its message says why.
type Refusal struct{ msg string }

func (r *Refusal) Error() string { return r.msg }

// Refuses marks Refusal as an error Finish reports as a refusal.
func (*Refusal) Refuses() {}

// Refuse is a Refusal whose message is format filled with args.
func Refuse(format string, args ...any) error {
	return &Refusal{msg: fmt.Sprintf(format, args...)}
}

// refuser is an error that refuses the command. A package that does not import
// this one, such as reviewgit, makes its own error one by declaring Refuses.
type refuser interface {
	error
	Refuses()
}

// Finish turns a command's outcome into its exit status. A refusal prints
// `refused:` and its reason to stderr and exits 1; any other error is returned
// for the caller to report.
func Finish(stderr io.Writer, err error) (int, error) {
	var r refuser
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &r):
		fmt.Fprintf(stderr, "refused: %s\n", r.Error())
		return 1, nil
	default:
		return 0, err
	}
}

// Print writes v to w as Dumps renders it, on a line of its own.
func Print(w io.Writer, v any) error {
	out, err := Dumps(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", out)
	return err
}
