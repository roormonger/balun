package secrets_test

import "runtime"

// runtimeUnix says whether file modes mean something on this OS.
func runtimeUnix() bool { return runtime.GOOS != "windows" }
