package sshtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const sudoShim = `#!/bin/sh
while [ $# -gt 0 ]; do
	case "$1" in
	-n | -H) shift ;;
	-u) shift 2 ;;
	*) break ;;
	esac
done
exec "$@"
`

const ssShim = `#!/bin/sh
case "$*" in
*-u*) proto=UDP; filter="" ;;
*) proto=TCP; filter="-sTCP:LISTEN" ;;
esac
lsof -nP -i$proto $filter -Fn 2>/dev/null | sed -n 's/^n//p' | sort -u | while read -r addr; do
	echo "LISTEN 0 0 ${addr%%->*} *:*"
done
`

// HOME is dir, so that the login shell does not read the developer's own profile.
func Shell(dir string) (Handler, error) {
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(sudoShim), 0o700); err != nil {
		return nil, err
	}
	if _, err := exec.LookPath("ss"); err != nil {
		if err := os.WriteFile(filepath.Join(dir, "ss"), []byte(ssShim), 0o700); err != nil {
			return nil, err
		}
	}
	env := append(os.Environ(), "HOME="+dir, "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(cmd string, stdin io.Reader, stdout, stderr io.Writer, stop <-chan struct{}) int {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		c := exec.CommandContext(ctx, "bash", "-c", cmd)
		c.Env, c.Dir = env, dir
		c.Stdout, c.Stderr = stdout, stderr
		in, err := c.StdinPipe()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 127
		}
		go func() {
			_, _ = io.Copy(in, stdin)
			_ = in.Close()
		}()
		c.WaitDelay = time.Second
		err = c.Run()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return 0
		case errors.As(err, &exit):
			return exit.ExitCode()
		}
		_, _ = fmt.Fprintln(stderr, err)
		return 127
	}, nil
}
