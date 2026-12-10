package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/erikldr/vb-downloader-2/internal/ebc"
)

const intervaloRegras = 6 * time.Hour

// gerenciadorRegras mantém as regras em uso: embutidas, em cache ou remotas.
// Regras remotas só substituem as atuais se forem válidas e de versão igual
// ou maior, então um executável novo nunca volta para regras velhas.
type gerenciadorRegras struct {
	mu     sync.RWMutex
	atuais *ebc.Regras
	origem string
	quando time.Time
	cache  string
	log    *Log
}

func novoGerenciadorRegras(cache string, log *Log) *gerenciadorRegras {
	g := &gerenciadorRegras{atuais: RegrasEmbutidas(), origem: "embutidas", cache: cache, log: log}
	if b, err := os.ReadFile(cache); err == nil {
		if r, err := ebc.Interpretar(b); err == nil && r.Versao >= g.atuais.Versao {
			st, _ := os.Stat(cache)
			g.atuais, g.origem, g.quando = r, "cache", st.ModTime()
		}
	}
	return g
}

func (g *gerenciadorRegras) atual() *ebc.Regras {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.atuais
}

func (g *gerenciadorRegras) info() (int, string, time.Time) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.atuais.Versao, g.origem, g.quando
}

func (g *gerenciadorRegras) laco(ctx context.Context, c *http.Client, url func() string) {
	for {
		if u := url(); u != "" {
			if err := g.atualizar(ctx, c, u); err != nil {
				g.log.Aviso("não consegui atualizar as regras (%v); usando versão %d (%s)", err, g.atual().Versao, g.origem)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(intervaloRegras):
		}
	}
}

func (g *gerenciadorRegras) atualizar(ctx context.Context, c *http.Client, u string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	r, err := ebc.Interpretar(b)
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Versao < g.atuais.Versao {
		return nil // remoto mais velho que o executável: mantém
	}
	if r.Versao > g.atuais.Versao {
		g.log.Info("regras atualizadas: versão %d → %d", g.atuais.Versao, r.Versao)
	}
	g.atuais, g.origem, g.quando = r, "remotas", time.Now()
	if err := gravarAtomico(g.cache, b); err != nil {
		g.log.Aviso("não consegui gravar o cache das regras: %v", err)
	}
	return nil
}
