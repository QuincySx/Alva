package hub

import "context"

// RemoteCommandKey identifies one ordered writer. It confers no authorization.
type RemoteCommandKey struct {
	Scope, Client [16]byte
}
type RemoteCommand struct {
	Seq          uint64
	Digest       [32]byte
	Finished, OK bool
}

// RemoteCommandStore must commit the claim before the host dispatches a command.
// A missing final outcome never permits a second dispatch of that sequence.
type RemoteCommandStore interface {
	LastRemoteCommand(context.Context, RemoteCommandKey) (RemoteCommand, error)
	ClaimRemoteCommand(context.Context, RemoteCommandKey, RemoteCommand) (bool, error)
	FinishRemoteCommand(context.Context, RemoteCommandKey, RemoteCommand) error
}
