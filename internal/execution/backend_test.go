package execution

import (
	"reflect"
	"testing"

	"github.com/ananta888/dockweave/internal/dockerclient"
)

// The Docker client must satisfy the backend contract.
var _ Backend = (*dockerclient.Client)(nil)

func TestDockerClientImplementsBackend(t *testing.T) {
	// The compile-time assertion above is the test; this keeps `go test`
	// reporting the contract.
	var b Backend = (*dockerclient.Client)(nil)
	if reflect.TypeOf(b) == nil {
		t.Fatal("nil backend")
	}
}
