//go:build !windows

package gui

import (
	"errors"

	"github.com/skitvandarken/vextn-connect/internal/engine"
)

func Run(_ *engine.Engine) error {
	return errors.New("a interface grafica nativa do vextn-connect destina-se a Windows; use subcomandos CLI neste SO (status, diagnose, activate, repair, watchdog)")
}
