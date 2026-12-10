// Package ebc sabe encontrar e baixar o arquivo da Voz do Brasil no site da EBC.
package ebc

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // fuso de Brasília embutido: não depende do Windows
)

// BRT é o fuso de Brasília. Todas as datas de edição são calculadas nele,
// independentemente do fuso configurado no PC.
var BRT = func() *time.Location {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		return time.FixedZone("BRT", -3*3600)
	}
	return loc
}()

// HostPermitido limita downloads e redirecionamentos aos servidores da EBC,
// mesmo que as regras remotas sejam alteradas por engano.
var HostPermitido = func(host string) bool {
	h := strings.ToLower(host)
	return h == "ebc.com.br" || strings.HasSuffix(h, ".ebc.com.br")
}

// Regras descreve como achar o arquivo do dia. Vem de regras.json.
type Regras struct {
	Versao          int      `json:"versao"`
	Paginas         []string `json:"paginas"`
	RegexLink       string   `json:"regex_link"`
	RegexData       string   `json:"regex_data"`
	Exigir          []string `json:"exigir"`
	Excluir         []string `json:"excluir"`
	Modelos         []string `json:"modelos"`
	SemEdicao       []string `json:"sem_edicao"`
	TamanhoMinimoMB float64  `json:"tamanho_minimo_mb"`

	reLink    *regexp.Regexp
	reData    *regexp.Regexp
	semEdicao map[string]bool
}

// Interpretar lê e valida um regras.json.
func Interpretar(b []byte) (*Regras, error) {
	var r Regras
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("regras inválidas: %w", err)
	}
	if r.Versao < 1 {
		return nil, errors.New("regras sem versão")
	}
	if len(r.Paginas) == 0 && len(r.Modelos) == 0 {
		return nil, errors.New("regras sem páginas nem modelos")
	}
	var err error
	if r.reLink, err = regexp.Compile(r.RegexLink); err != nil {
		return nil, fmt.Errorf("regex_link: %w", err)
	}
	if r.reData, err = regexp.Compile(r.RegexData); err != nil {
		return nil, fmt.Errorf("regex_data: %w", err)
	}
	for _, g := range []string{"d", "m", "a"} {
		if r.reData.SubexpIndex(g) < 0 {
			return nil, fmt.Errorf("regex_data precisa do grupo (?P<%s>...)", g)
		}
	}
	for _, u := range append(append([]string{}, r.Paginas...), r.Modelos...) {
		p, err := url.Parse(r.expandirCom(u, time.Date(2026, 1, 2, 0, 0, 0, 0, BRT)))
		if err != nil || !HostPermitido(p.Hostname()) {
			return nil, fmt.Errorf("endereço fora da EBC nas regras: %s", u)
		}
	}
	if r.TamanhoMinimoMB <= 0 {
		r.TamanhoMinimoMB = 15
	}
	r.semEdicao = map[string]bool{}
	for _, d := range r.SemEdicao {
		r.semEdicao[strings.TrimSpace(d)] = true
	}
	return &r, nil
}

// DiaSemEdicao diz se a data está marcada como sem programa (feriado etc.).
func (r *Regras) DiaSemEdicao(dia time.Time) bool {
	return r.semEdicao[dia.In(BRT).Format("2006-01-02")]
}

// TamanhoMinimo em bytes. Abaixo disso o arquivo é considerado inválido.
func (r *Regras) TamanhoMinimo() int64 {
	return int64(r.TamanhoMinimoMB * 1024 * 1024)
}

// Expandir gera as URLs dos modelos para o dia.
func (r *Regras) Expandir(dia time.Time) []string {
	out := make([]string, 0, len(r.Modelos))
	for _, m := range r.Modelos {
		out = append(out, r.expandirCom(m, dia))
	}
	return out
}

func (r *Regras) expandirCom(modelo string, dia time.Time) string {
	d := dia.In(BRT)
	return strings.NewReplacer(
		"{AAAA}", fmt.Sprintf("%04d", d.Year()),
		"{AA}", fmt.Sprintf("%02d", d.Year()%100),
		"{MM}", fmt.Sprintf("%02d", int(d.Month())),
		"{M}", strconv.Itoa(int(d.Month())),
		"{DD}", fmt.Sprintf("%02d", d.Day()),
		"{D}", strconv.Itoa(d.Day()),
	).Replace(modelo)
}

// nomeAceito aplica as listas exigir/excluir ao nome do arquivo.
func (r *Regras) nomeAceito(nome string) bool {
	nome = strings.ToLower(nome)
	for _, e := range r.Exigir {
		if !strings.Contains(nome, strings.ToLower(e)) {
			return false
		}
	}
	for _, e := range r.Excluir {
		if strings.Contains(nome, strings.ToLower(e)) {
			return false
		}
	}
	return true
}

// dataDoNome extrai a data de nomes como 9-12-26, 09-12-26 ou 09-12-2026.
func (r *Regras) dataDoNome(nome string) (time.Time, bool) {
	m := r.reData.FindStringSubmatch(nome)
	if m == nil {
		return time.Time{}, false
	}
	d, _ := strconv.Atoi(m[r.reData.SubexpIndex("d")])
	mes, _ := strconv.Atoi(m[r.reData.SubexpIndex("m")])
	a, _ := strconv.Atoi(m[r.reData.SubexpIndex("a")])
	if a < 100 {
		a += 2000
	}
	t := time.Date(a, time.Month(mes), d, 0, 0, 0, 0, BRT)
	if t.Day() != d || int(t.Month()) != mes { // 31-02 etc.
		return time.Time{}, false
	}
	return t, true
}

// MesmoDia compara datas no fuso de Brasília.
func MesmoDia(a, b time.Time) bool {
	ya, ma, da := a.In(BRT).Date()
	yb, mb, db := b.In(BRT).Date()
	return ya == yb && ma == mb && da == db
}
