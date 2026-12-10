// Package vbdownloader só existe para embutir as regras padrão no executável.
package vbdownloader

import _ "embed"

// RegrasPadrao é a cópia embutida de regras.json, usada quando não há
// versão remota (ou em cache) mais nova.
//
//go:embed regras.json
var RegrasPadrao []byte
