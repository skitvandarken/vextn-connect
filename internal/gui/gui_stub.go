//go:build !windows && !linux

package gui

import (
	"errors"

	"github.com/skitvandarken/vextn-connect/internal/engine"
)

func Run(_ *engine.Engine) error {
	return errors.New("a interface grafica do vextn-connect e suportada em Windows e Linux; use subcomandos CLI neste SO (status, diagnose, activate, repair, watchdog)")
}
