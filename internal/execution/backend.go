// Package execution defines the backend interface the agent service uses to
// launch agents. Docker is the default implementation; the local process
// backend (ADR 0004) will implement the same interface.
package execution

import (
	"context"
	"io"

	"github.com/ananta888/dockweave/internal/dockerclient"
)

// Backend is the lifecycle and I/O surface the agent service needs. It is
// deliberately narrow: the service must not depend on Docker types beyond the
// container spec.
type Backend interface {
	EnsureImage(ctx context.Context, ref string, out io.Writer) error
	EnsureNetwork(ctx context.Context, name string, internal bool) (string, error)
	NetworkGateway(ctx context.Context, name string) (string, error)
	NetworkInterface(ctx context.Context, name string) (string, error)
	Create(ctx context.Context, spec dockerclient.ContainerSpec) (string, error)
	Start(ctx context.Context, containerID string) error
	Stop(ctx context.Context, containerID string, timeoutSec int) error
	Remove(ctx context.Context, containerID string, force bool) error
	FindByAgent(ctx context.Context, agentID string) (string, error)
	State(ctx context.Context, containerID string) (string, error)
	ExecOutput(ctx context.Context, containerID string, cmd []string) (string, error)
}

// DockerBackend is the default implementation.
type DockerBackend = dockerclient.Client
