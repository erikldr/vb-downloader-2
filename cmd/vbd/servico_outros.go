//go:build !windows

package main

import "errors"

var errSoWindows = errors.New("disponível só no Windows; no Linux use \"vbd executar\" com systemd")

func eServico() bool     { return false }
func rodarServico()      {}
func instalar() error    { return errSoWindows }
func desinstalar() error { return errSoWindows }
func iniciar() error     { return errSoWindows }
func parar() error       { return errSoWindows }
