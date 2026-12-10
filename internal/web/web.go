// Package web é a tela local de status e configuração (só em 127.0.0.1).
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/erikldr/vb-downloader-2/internal/app"
	"github.com/erikldr/vb-downloader-2/internal/ebc"
)

//go:embed modelos/*.html
var arquivos embed.FS

var paginas = template.Must(template.New("").Funcs(template.FuncMap{
	"hora": func(t time.Time) string {
		if t.IsZero() {
			return "—"
		}
		return t.In(ebc.BRT).Format("02/01/2006 15:04")
	},
	"tem": func(dias []int, d int) bool {
		for _, x := range dias {
			if x == d {
				return true
			}
		}
		return false
	},
}).ParseFS(arquivos, "modelos/*.html"))

type servidor struct {
	a     *app.App
	porta int
}

// Servir roda a tela até ctx ser cancelado. Se a porta estiver ocupada,
// registra o erro e segue: o download não depende da tela.
func Servir(ctx context.Context, a *app.App) {
	porta := a.Config().Porta
	s := &servidor{a: a, porta: porta}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.inicio)
	mux.HandleFunc("POST /baixar", s.baixar)
	mux.HandleFunc("GET /config", s.config)
	mux.HandleFunc("POST /config", s.salvarConfig)
	mux.HandleFunc("GET /diagnostico", s.diagnostico)
	mux.HandleFunc("GET /logs", s.logs)
	mux.HandleFunc("GET /status.json", s.statusJSON)

	srv := &http.Server{
		Addr:              net.JoinHostPort("127.0.0.1", strconv.Itoa(porta)),
		Handler:           s.protegido(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	a.Log.Info("tela de configuração em http://localhost:%d", porta)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		a.Log.Erro("tela de configuração indisponível: %v (o download continua funcionando)", err)
	}
}

// protegido impede que sites abertos no navegador mexam na configuração
// (DNS rebinding e formulários de outra origem).
func (s *servidor) protegido(h http.Handler) http.Handler {
	hosts := map[string]bool{}
	for _, n := range []string{"127.0.0.1", "localhost", "[::1]"} {
		hosts[fmt.Sprintf("%s:%d", n, s.porta)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hosts[strings.ToLower(r.Host)] {
			http.Error(w, "acesso permitido só por http://localhost", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			o := r.Header.Get("Origin")
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (o != "" && o != "null" && !hosts[strings.TrimPrefix(strings.ToLower(o), "http://")]) {
				http.Error(w, "origem não permitida", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'")
		h.ServeHTTP(w, r)
	})
}

type dados struct {
	Pagina   string
	Versao   string
	Estacao  string
	Situacao app.Situacao
	Config   app.Config
	Itens    []app.ItemDiag
	Log      string
	Aviso    string
	Erro     string
	Atualiza bool
}

func (s *servidor) render(w http.ResponseWriter, nome string, d dados) {
	d.Pagina, d.Versao = nome, s.a.Versao
	if d.Estacao == "" {
		d.Estacao = s.a.Config().NomeEstacao
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := paginas.ExecuteTemplate(w, nome+".html", d); err != nil {
		s.a.Log.Erro("tela: %v", err)
	}
}

func (s *servidor) inicio(w http.ResponseWriter, r *http.Request) {
	d := dados{Situacao: s.a.Situacao(), Config: s.a.Config(), Atualiza: true}
	if r.URL.Query().Has("pedido") {
		d.Aviso = "Download solicitado. Esta página se atualiza sozinha."
	}
	s.render(w, "inicio", d)
}

func (s *servidor) baixar(w http.ResponseWriter, r *http.Request) {
	s.a.BaixarAgora()
	http.Redirect(w, r, "/?pedido=1", http.StatusSeeOther)
}

func (s *servidor) config(w http.ResponseWriter, r *http.Request) {
	d := dados{Config: s.a.Config()}
	if r.URL.Query().Has("salvo") {
		d.Aviso = "Configuração salva e aplicada."
	}
	s.render(w, "config", d)
}

func (s *servidor) salvarConfig(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	atual := s.a.Config()
	c := atual
	c.NomeEstacao = r.FormValue("nome_estacao")
	c.PastaDestino = r.FormValue("pasta_destino")
	c.NomeArquivo = r.FormValue("nome_arquivo")
	c.HoraInicio = r.FormValue("hora_inicio")
	c.HoraLimite = r.FormValue("hora_limite")
	c.IntervaloMin, _ = strconv.Atoi(r.FormValue("intervalo_minutos"))
	c.HealthcheckURL = r.FormValue("healthcheck_url")
	c.RegrasURL = r.FormValue("regras_url")
	c.Proxy = r.FormValue("proxy")
	c.Porta, _ = strconv.Atoi(r.FormValue("porta"))
	c.DiasSemana = nil
	for _, v := range r.Form["dias"] {
		if d, err := strconv.Atoi(v); err == nil {
			c.DiasSemana = append(c.DiasSemana, d)
		}
	}
	if err := s.a.SalvarConfig(c); err != nil {
		s.render(w, "config", dados{Config: c, Erro: err.Error()})
		return
	}
	if c.Porta != atual.Porta {
		s.render(w, "config", dados{Config: c, Aviso: fmt.Sprintf("Salvo. A nova porta (%d) vale depois de reiniciar o serviço.", c.Porta)})
		return
	}
	http.Redirect(w, r, "/config?salvo=1", http.StatusSeeOther)
}

func (s *servidor) diagnostico(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	s.render(w, "diagnostico", dados{Itens: s.a.Diagnosticar(ctx)})
}

func (s *servidor) logs(w http.ResponseWriter, r *http.Request) {
	s.render(w, "logs", dados{Log: s.a.Log.Fim(64 << 10)})
}

func (s *servidor) statusJSON(w http.ResponseWriter, r *http.Request) {
	sit := s.a.Situacao()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"versao": s.a.Versao, "tipo": sit.Tipo, "titulo": sit.Titulo, "detalhe": sit.Detalhe,
		"arquivo": sit.Arquivo, "ultimo_dia": sit.Estado.UltimoDia, "agora": sit.Agora,
	})
}
