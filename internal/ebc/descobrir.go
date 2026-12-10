package ebc

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"time"
)

// Candidato é uma URL que pode conter a edição do dia.
type Candidato struct {
	URL    string
	Origem string // "página" ou "modelo"
}

// Descoberta é o resultado de procurar a edição de um dia.
type Descoberta struct {
	Candidatos  []Candidato
	LinksVistos []string // todos os .mp3 vistos nas páginas (para diagnóstico)
	ErrosPagina []string
}

// Descobrir procura a edição do dia: primeiro nos links publicados nas
// páginas da EBC, depois nos modelos de URL. Os links da página vêm antes,
// porque refletem o nome real usado pela EBC.
func Descobrir(ctx context.Context, c *http.Client, r *Regras, dia time.Time) Descoberta {
	var d Descoberta
	vistos := map[string]bool{}

	for _, pg := range r.Paginas {
		corpo, err := obterPagina(ctx, c, pg)
		if err != nil {
			d.ErrosPagina = append(d.ErrosPagina, fmt.Sprintf("%s: %v", pg, err))
			continue
		}
		for _, m := range r.reLink.FindAllString(corpo, -1) {
			link := html.UnescapeString(m)
			if vistos[link] {
				continue
			}
			vistos[link] = true
			d.LinksVistos = append(d.LinksVistos, link)

			u, err := url.Parse(link)
			if err != nil || !HostPermitido(u.Hostname()) {
				continue
			}
			nome := path.Base(u.Path)
			if !r.nomeAceito(nome) {
				continue
			}
			if data, ok := r.dataDoNome(nome); ok && MesmoDia(data, dia) {
				d.Candidatos = append(d.Candidatos, Candidato{URL: link, Origem: "página"})
			}
		}
	}

	for _, m := range r.Expandir(dia) {
		if !vistos[m] {
			vistos[m] = true
			d.Candidatos = append(d.Candidatos, Candidato{URL: m, Origem: "modelo"})
		}
	}
	return d
}

func obterPagina(ctx context.Context, c *http.Client, pg string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pg, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	return string(b), nil
}
