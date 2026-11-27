// INPUT: errors
// OUTPUT: ErrSharedDirectory, the platform-neutral refusal of an existing directory others can access
// POS: [platform / OS primitive] Lets an entry explain the refusal without parsing text; the check itself stays strict.
package privatefs

import "errors"

// ErrSharedDirectory reports an existing private directory whose Unix mode
// permits group or world access. EnsureDir refuses it and never tightens it.
var ErrSharedDirectory = errors.New("private filesystem directory permits group or world access")
