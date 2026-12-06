package macoselectron

import (
	"context"
	"io"
	"os/exec"
)

type commandRunner func(
	ctx context.Context,
	name string,
	args []string,
	dir string,
	env []string,
	stdout io.Writer,
	stderr io.Writer,
) error

func runCommand(
	ctx context.Context,
	name string,
	args []string,
	dir string,
	env []string,
	stdout io.Writer,
	stderr io.Writer,
) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	command.Env = env
	command.Stdout = stdout
	command.Stderr = stderr
	return command.Run()
}
