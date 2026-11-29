# Optional. Source this to build with a Go tool chain unpacked into .tools/go of this folder
# instead of one installed on the system:   . ./env.sh
# Without that folder it changes nothing.
_here="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
if [ -d "$_here/.tools/go" ]; then
  _native="$_here"
  command -v cygpath >/dev/null 2>&1 && _native="$(cygpath -m "$_here")"
  export GOROOT="$_native/.tools/go"
  export GOPATH="$_native/.tools/gopath"
  export GOCACHE="$_native/.tools/gocache"
  export GOTOOLCHAIN=local
  export PATH="$_here/.tools/go/bin:$PATH"
fi
unset _here _native
