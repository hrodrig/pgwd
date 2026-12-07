# pgwd terminal demo — run from repository root:
#   make install && PATH="$(go env GOPATH)/bin:$PATH" bash -c "vhs docs/demo.tape"
#
# Prepend GOPATH/bin when invoking vhs so a stale Homebrew (or PATH) binary
# does not shadow the VERSION-built binary from `make install`.
# Use bash -c (not bare vhs from zsh).
#
# Requires: vhs (https://github.com/charmbracelet/vhs), make, Go toolchain.
# Sample config and defaults use package paths (/etc/pgwd, /var/lib/pgwd).
# Do not record commands that print $HOME or other machine-local paths.
#
# Set directives must stay at the top. VHS ignores Set after Require/Env.

Output docs/demo.gif

Set Shell "bash"
Set FontSize 14
Set Width 960
Set Height 640
Set Padding 20

Require make
Env PS1 "\[\e[32m\]$ "
Env PS0 "\[\e[0m\]"

Enter
Sleep 300ms

# Install VERSION-built binary to GOPATH/bin
Type "make install"
Enter
Sleep 2s

# Help (secret-safe; does not dump config values)
Type "pgwd -h"
Enter
Sleep 2s

# Version / build metadata
Type "pgwd --version"
Enter
Sleep 1s

# Sample YAML with canonical package paths only
Type "pgwd --print-sample-config 2>&1 | head -n 22"
Enter
Sleep 2s

# Validation: missing database URL
Type "pgwd"
Enter
Sleep 2s

Type "exit"
Enter
Sleep 500ms
