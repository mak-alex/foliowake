//go:build !unix

package service

import "os/exec"

func configureShtormProcess(_ *exec.Cmd) {}
