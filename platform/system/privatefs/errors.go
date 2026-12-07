package privatefs

import "errors"

// ErrSharedDirectory reports an existing private directory whose Unix mode
// permits group or world access. EnsureDir refuses it and never tightens it.
var ErrSharedDirectory = errors.New("private filesystem directory permits group or world access")
