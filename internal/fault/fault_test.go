package fault

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"syscall"
	"testing"
)

func TestCauses(t *testing.T) {
	_, refused := http.Get("http://127.0.0.1:1/")
	for err, want := range map[error]Cause{
		refused: Network,
		fmt.Errorf("writing: %w", &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}): Disk,
		&os.PathError{Op: "open", Path: "/dev/kfd", Err: syscall.EACCES}:                      Permission,
		errors.New("tar: model.gguf: Cannot write: No space left on device"):                  Disk,
		fmt.Errorf("step: %w", New(Fingerprint, errors.New("not the expected one"))):          Fingerprint,
		Or(New(Tools, errors.New("no git")), Engine):                                          Tools,
		Or(errors.New("it crashed"), Engine):                                                  Engine,
		errors.New("something else"):                                                          "",
	} {
		if got := Of(err); got != want {
			t.Errorf("%v: %q, want %q", err, got, want)
		}
	}
	if p := PlainOf(fmt.Errorf("x: %w", Say(Disk, "The drive is full.", errors.New("raw")))); p != "The drive is full." {
		t.Errorf("the sentence is lost: %q", p)
	}
}
