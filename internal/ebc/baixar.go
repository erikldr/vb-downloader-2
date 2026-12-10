package ebc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

// ErrNaoEncontrado indica que a URL não existe (ainda) no servidor.
var ErrNaoEncontrado = errors.New("não encontrado (404)")

// Resultado de um download concluído e validado, ainda não publicado.
type Resultado struct {
	URL     string
	Parcial string // arquivo .part pronto para virar o definitivo
	Bytes   int64
	SHA256  string
}

const (
	tempoMaximoDownload = 30 * time.Minute
	tempoSemDados       = 90 * time.Second
)

// Baixar transfere a URL para <pasta>/<nomeFinal>.part, validando que é
// mesmo um MP3 completo. Nunca toca no arquivo definitivo: use Publicar.
func Baixar(ctx context.Context, c *http.Client, link, pasta, nomeFinal string, minimo int64) (*Resultado, error) {
	ctx, cancel := context.WithTimeout(ctx, tempoMaximoDownload)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return nil, ErrNaoEncontrado
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if !HostPermitido(resp.Request.URL.Hostname()) {
		return nil, fmt.Errorf("redirecionado para fora da EBC: %s", resp.Request.URL.Host)
	}
	if ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); strings.HasPrefix(ct, "text/") || strings.Contains(ct, "json") || strings.Contains(ct, "html") {
		return nil, fmt.Errorf("resposta não é áudio (%s)", ct)
	}
	if resp.ContentLength > 0 && resp.ContentLength < minimo {
		return nil, fmt.Errorf("arquivo pequeno demais (%s)", tamanho(resp.ContentLength))
	}

	parcial := filepath.Join(pasta, nomeFinal+".part")
	f, err := os.Create(parcial)
	if err != nil {
		return nil, fmt.Errorf("não consegui gravar na pasta: %w", err)
	}
	falhar := func(e error) (*Resultado, error) {
		f.Close()
		os.Remove(parcial)
		return nil, e
	}

	var parado atomic.Bool
	vigia := time.AfterFunc(tempoSemDados, func() { parado.Store(true); cancel() })
	defer vigia.Stop()
	corpo := &leitorVigiado{r: resp.Body, vigia: vigia, d: tempoSemDados}

	h := sha256.New()
	w := io.MultiWriter(f, h)

	cab := make([]byte, 3)
	if _, err := io.ReadFull(corpo, cab); err != nil {
		return falhar(fmt.Errorf("resposta vazia: %w", err))
	}
	if !pareceMP3(cab) {
		return falhar(errors.New("o conteúdo não é MP3"))
	}
	if _, err := w.Write(cab); err != nil {
		return falhar(err)
	}
	n, err := io.Copy(w, corpo)
	n += int64(len(cab))
	if err != nil {
		if parado.Load() {
			err = fmt.Errorf("download parou de receber dados por %s", tempoSemDados)
		}
		return falhar(fmt.Errorf("download interrompido em %s: %w", tamanho(n), err))
	}
	if resp.ContentLength > 0 && n != resp.ContentLength {
		return falhar(fmt.Errorf("download incompleto: %s de %s", tamanho(n), tamanho(resp.ContentLength)))
	}
	if n < minimo {
		return falhar(fmt.Errorf("arquivo pequeno demais (%s)", tamanho(n)))
	}
	if err := f.Sync(); err != nil {
		return falhar(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(parcial)
		return nil, err
	}
	return &Resultado{URL: resp.Request.URL.String(), Parcial: parcial, Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// Publicar troca o arquivo definitivo pelo novo de forma atômica: o sistema
// de automação nunca vê um arquivo pela metade. Falha se o arquivo estiver
// aberto por outro programa; nesse caso o .part é mantido para nova tentativa.
func Publicar(parcial, final string) error {
	if err := os.Rename(parcial, final); err != nil {
		return fmt.Errorf("não consegui substituir %s (o arquivo pode estar em uso): %w", filepath.Base(final), err)
	}
	return nil
}

func pareceMP3(b []byte) bool {
	if len(b) < 3 {
		return false
	}
	return string(b[:3]) == "ID3" || (b[0] == 0xFF && b[1]&0xE0 == 0xE0)
}

type leitorVigiado struct {
	r     io.Reader
	vigia *time.Timer
	d     time.Duration
}

func (l *leitorVigiado) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	if n > 0 {
		l.vigia.Reset(l.d)
	}
	return n, err
}

func tamanho(n int64) string {
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}
