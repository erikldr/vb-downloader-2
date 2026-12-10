// Package app junta configuração, agendamento, alertas e diagnóstico.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	vbdownloader "github.com/erikldr/vb-downloader-2"
	"github.com/erikldr/vb-downloader-2/internal/ebc"
)

// App é o serviço em execução.
type App struct {
	Versao  string
	Dados   string
	Log     *Log
	Relogio *ebc.Relogio
	Console bool

	mu          sync.RWMutex
	cfg         Config
	cliente     *http.Client
	clienteProx string

	estMu sync.Mutex
	est   Estado

	regras   *gerenciadorRegras
	simples  *http.Client // healthchecks e regras remotas
	baixando atomic.Bool
	gatilho  chan struct{}
	agora    func() time.Time // hora de Brasília corrigida (trocável nos testes)
}

func (a *App) caminho(nome string) string { return filepath.Join(a.Dados, nome) }

// Novo prepara o App: pasta de dados, log, config, estado e regras.
func Novo(versao string, console bool) (*App, error) {
	a := &App{
		Versao:  versao,
		Dados:   PastaDados(),
		Relogio: &ebc.Relogio{},
		Console: console,
		simples: &http.Client{Timeout: 30 * time.Second},
		gatilho: make(chan struct{}, 1),
	}
	a.agora = a.Relogio.Agora
	if err := os.MkdirAll(a.Dados, 0o755); err != nil {
		return nil, fmt.Errorf("não consegui criar %s: %w", a.Dados, err)
	}
	var tela io.Writer
	if console {
		tela = os.Stdout
	}
	var err error
	if a.Log, err = abrirLog(filepath.Join(a.Dados, "logs", "vbd.log"), tela, a.Relogio.Agora); err != nil {
		return nil, err
	}
	cfg, err := CarregarConfig(a.caminho("config.json"))
	if err != nil {
		a.Log.Erro("%v; usando configuração padrão", err)
		cfg = ConfigPadrao()
	}
	if err := cfg.Validar(); err != nil {
		a.Log.Aviso("configuração com problema: %v", err)
	}
	a.cfg = cfg
	a.est = carregarEstado(a.caminho("estado.json"))
	a.regras = novoGerenciadorRegras(a.caminho("regras-cache.json"), a.Log)
	return a, nil
}

// Config devolve uma cópia da configuração atual.
func (a *App) Config() Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	c := a.cfg
	c.DiasSemana = append([]int(nil), a.cfg.DiasSemana...)
	return c
}

// SalvarConfig valida, grava e aplica na hora.
func (a *App) SalvarConfig(c Config) error {
	c.Normalizar()
	if err := c.Validar(); err != nil {
		return err
	}
	if _, err := ebc.NovoCliente(nil, c.Proxy, a.Versao); err != nil {
		return err
	}
	if err := SalvarConfig(a.caminho("config.json"), c); err != nil {
		return fmt.Errorf("não consegui gravar a configuração: %w", err)
	}
	a.mu.Lock()
	a.cfg = c
	a.mu.Unlock()
	a.Log.Info("configuração salva: pasta=%s arquivo=%s.mp3 janela=%s–%s", c.PastaDestino, c.NomeArquivo, c.HoraInicio, c.HoraLimite)
	return nil
}

// Cliente HTTP para a EBC, recriado se o proxy mudar.
func (a *App) Cliente() (*http.Client, error) {
	cfg := a.Config()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cliente == nil || a.clienteProx != cfg.Proxy {
		c, err := ebc.NovoCliente(a.Relogio, cfg.Proxy, a.Versao)
		if err != nil {
			return nil, err
		}
		a.cliente, a.clienteProx = c, cfg.Proxy
	}
	return a.cliente, nil
}

// Estado devolve uma cópia do estado persistido.
func (a *App) Estado() Estado {
	a.estMu.Lock()
	defer a.estMu.Unlock()
	return a.est
}

func (a *App) mudarEstado(f func(*Estado)) {
	a.estMu.Lock()
	defer a.estMu.Unlock()
	f(&a.est)
	if err := salvarEstado(a.caminho("estado.json"), a.est); err != nil {
		a.Log.Erro("não consegui gravar o estado: %v", err)
	}
}

// RegrasInfo descreve as regras em uso.
func (a *App) RegrasInfo() (versao int, origem string, quando time.Time) {
	return a.regras.info()
}

// Baixando diz se há um download em andamento.
func (a *App) Baixando() bool { return a.baixando.Load() }

// BaixarAgora pede uma tentativa imediata, ignorando dia e horário.
func (a *App) BaixarAgora() {
	select {
	case a.gatilho <- struct{}{}:
	default:
	}
}

// Rodar é o laço principal; termina quando ctx é cancelado.
func (a *App) Rodar(ctx context.Context) {
	cfg := a.Config()
	a.Log.Info("VB Downloader %s iniciado (dados em %s)", a.Versao, a.Dados)
	a.Log.Info("pasta=%s arquivo=%s.mp3 janela=%s–%s a cada %d min", cfg.PastaDestino, cfg.NomeArquivo, cfg.HoraInicio, cfg.HoraLimite, cfg.IntervaloMin)

	go a.regras.laco(ctx, a.simples, func() string { return a.Config().RegrasURL })
	go a.anunciarInicio(ctx)

	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	a.ciclo(ctx, false)
	for {
		select {
		case <-ctx.Done():
			a.Log.Info("VB Downloader encerrado")
			return
		case <-t.C:
			a.ciclo(ctx, false)
		case <-a.gatilho:
			a.Log.Info("download manual solicitado")
			a.ciclo(ctx, true)
		}
	}
}

func (a *App) anunciarInicio(ctx context.Context) {
	select {
	case <-time.After(20 * time.Second): // dá tempo para a rede subir
	case <-ctx.Done():
		return
	}
	itens := a.Diagnosticar(ctx)
	var b strings.Builder
	problemas := 0
	for _, it := range itens {
		if it.Situacao != "ok" {
			problemas++
		}
		fmt.Fprintf(&b, "[%s] %s: %s\n", it.Situacao, it.Nome, it.Detalhe)
	}
	if problemas > 0 {
		a.Log.Aviso("diagnóstico de início com %d ponto(s) de atenção:\n%s", problemas, b.String())
	} else {
		a.Log.Info("diagnóstico de início: tudo certo")
	}
	a.avisar(ctx, "/log", "Serviço iniciado.\n"+b.String())
}

// ciclo decide se é hora de tentar e tenta. Chamado a cada 30 s.
func (a *App) ciclo(ctx context.Context, forcar bool) {
	cfg := a.Config()
	regras := a.regras.atual()
	agora := a.agora()
	hoje := agora.Format("2006-01-02")
	est := a.Estado()
	final := cfg.ArquivoFinal()
	intervalo := time.Duration(cfg.IntervaloMin) * time.Minute

	if est.UltimoDia == hoje && !forcar {
		return
	}

	// Baixado antes, mas o arquivo final estava em uso: só falta trocar.
	if est.PendenteDia == hoje && existe(est.PendenteParcial) {
		if err := ebc.Publicar(est.PendenteParcial, final); err != nil {
			if forcar || agora.Sub(est.UltimaTentativa) >= intervalo {
				a.Log.Aviso("%v", err)
				a.mudarEstado(func(e *Estado) { e.UltimaTentativa, e.UltimoErro = agora, err.Error() })
			}
			return
		}
		a.concluir(ctx, hoje, est.PendenteURL, est.PendenteBytes, est.PendenteSHA256, final)
		return
	}

	if !forcar {
		if !cfg.DiaDeEdicao(agora) {
			return
		}
		if regras.DiaSemEdicao(agora) {
			if est.FolgaAvisadaDia != hoje {
				a.Log.Info("hoje (%s) está marcado como dia sem edição", hoje)
				a.avisar(ctx, "", "Hoje não há edição da Voz do Brasil (marcado nas regras).")
				a.mudarEstado(func(e *Estado) { e.FolgaAvisadaDia = hoje })
			}
			return
		}
		ini, fim := cfg.Janela(agora)
		if agora.Before(ini) {
			return
		}
		tentouHoje := est.UltimaTentativa.In(ebc.BRT).Format("2006-01-02") == hoje
		if agora.After(fim) {
			if tentouHoje { // PC ligado depois do limite ainda faz uma tentativa
				a.avisarFalha(ctx, cfg, hoje)
				return
			}
			a.Log.Aviso("passou do horário limite (%s) sem nenhuma tentativa hoje: o PC ou o serviço estava desligado? Tentando uma vez.", cfg.HoraLimite)
		} else if tentouHoje && agora.Sub(est.UltimaTentativa) < intervalo {
			return
		}
	}

	a.tentar(ctx, cfg, regras, agora, final)
}

func (a *App) tentar(ctx context.Context, cfg Config, regras *ebc.Regras, agora time.Time, final string) {
	hoje := agora.Format("2006-01-02")
	a.baixando.Store(true)
	defer a.baixando.Store(false)
	a.mudarEstado(func(e *Estado) { e.UltimaTentativa = agora })

	falhou := func(err error) {
		a.Log.Aviso("tentativa falhou: %v", err)
		a.mudarEstado(func(e *Estado) { e.UltimoErro = err.Error() })
	}
	if err := os.MkdirAll(cfg.PastaDestino, 0o755); err != nil {
		falhou(fmt.Errorf("%w%s", err, dicaPasta(cfg.PastaDestino)))
		return
	}
	c, err := a.Cliente()
	if err != nil {
		falhou(err)
		return
	}
	res, err := BaixarEdicao(ctx, c, regras, agora, cfg.PastaDestino, filepath.Base(final), a.Log.Info)
	if err != nil {
		falhou(err)
		return
	}
	if err := ebc.Publicar(res.Parcial, final); err != nil {
		falhou(err)
		a.mudarEstado(func(e *Estado) {
			e.PendenteDia, e.PendenteParcial, e.PendenteURL = hoje, res.Parcial, res.URL
			e.PendenteBytes, e.PendenteSHA256 = res.Bytes, res.SHA256
		})
		return
	}
	a.concluir(ctx, hoje, res.URL, res.Bytes, res.SHA256, final)
}

func (a *App) concluir(ctx context.Context, hoje, link string, bytes int64, sha, final string) {
	agora := a.agora()
	a.mudarEstado(func(e *Estado) {
		e.UltimoDia, e.UltimoHorario, e.UltimaURL, e.UltimoBytes, e.UltimoSHA256 = hoje, agora, link, bytes, sha
		e.PendenteDia, e.PendenteParcial, e.PendenteURL, e.PendenteBytes, e.PendenteSHA256 = "", "", "", 0, ""
		e.UltimoErro = ""
	})
	msg := fmt.Sprintf("Edição de %s baixada: %s (%.1f MB) de %s", hoje, final, float64(bytes)/(1<<20), link)
	a.Log.Info("%s", msg)
	a.avisar(ctx, "", msg)
}

func (a *App) avisarFalha(ctx context.Context, cfg Config, hoje string) {
	est := a.Estado()
	if est.FalhaAvisadaDia == hoje {
		return
	}
	msg := fmt.Sprintf("Não consegui baixar a edição de %s até %s.\nÚltimo erro: %s", hoje, cfg.HoraLimite, est.UltimoErro)
	a.Log.Erro("%s", msg)
	a.avisar(ctx, "/fail", msg)
	a.mudarEstado(func(e *Estado) { e.FalhaAvisadaDia = hoje })
}

// avisar envia ao healthchecks.io (ou compatível). tipo: "", "/fail", "/log".
func (a *App) avisar(ctx context.Context, tipo, msg string) {
	cfg := a.Config()
	if cfg.HealthcheckURL == "" {
		return
	}
	corpo := fmt.Sprintf("[%s] VB Downloader %s\n%s", nomeOu(cfg.NomeEstacao), a.Versao, msg)
	go func() {
		for i := 1; i <= 5; i++ {
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, cfg.HealthcheckURL+tipo, strings.NewReader(corpo))
			resp, err := a.simples.Do(req)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode < 300 {
					return
				}
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			}
			a.Log.Aviso("aviso ao monitoramento falhou (tentativa %d): %v", i, err)
			select {
			case <-time.After(time.Duration(i) * 30 * time.Second):
			case <-ctx.Done():
				return
			}
		}
	}()
}

func nomeOu(s string) string {
	if s == "" {
		h, _ := os.Hostname()
		return h
	}
	return s
}

// BaixarEdicao procura e baixa a edição do dia. Devolve o .part validado.
func BaixarEdicao(ctx context.Context, c *http.Client, r *ebc.Regras, dia time.Time, pasta, nomeFinal string, info func(string, ...any)) (*ebc.Resultado, error) {
	d := ebc.Descobrir(ctx, c, r, dia)
	for _, e := range d.ErrosPagina {
		info("página da EBC indisponível: %s", e)
	}
	var erros []string
	naoEncontrados := 0
	for _, cand := range d.Candidatos {
		res, err := ebc.Baixar(ctx, c, cand.URL, pasta, nomeFinal, r.TamanhoMinimo())
		if err == nil {
			return res, nil
		}
		if errors.Is(err, ebc.ErrNaoEncontrado) {
			naoEncontrados++
		} else {
			erros = append(erros, fmt.Sprintf("%s (%s): %v", cand.URL, cand.Origem, err))
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}

	dataBR := dia.In(ebc.BRT).Format("02/01/2006")
	var b strings.Builder
	if len(d.ErrosPagina) > 0 {
		fmt.Fprintf(&b, "página da EBC indisponível (%s); ", strings.Join(d.ErrosPagina, "; "))
	} else {
		fmt.Fprintf(&b, "a página da EBC ainda não tem a edição de %s; ", dataBR)
	}
	fmt.Fprintf(&b, "%d endereço(s) testado(s), %d não encontrado(s)", len(d.Candidatos), naoEncontrados)
	if len(erros) > 0 {
		fmt.Fprintf(&b, "; erros: %s", strings.Join(erros, " | "))
	}
	if recentes := linksDoPrograma(d.LinksVistos, 3); len(recentes) > 0 {
		fmt.Fprintf(&b, "; links mais recentes na página: %s", strings.Join(recentes, ", "))
	}
	return nil, errors.New(b.String())
}

// linksDoPrograma mostra os nomes publicados, para perceber mudanças de formato.
func linksDoPrograma(links []string, max int) []string {
	var out []string
	for _, l := range links {
		if strings.Contains(strings.ToLower(l), "voz-do-brasil") && !strings.Contains(strings.ToLower(l), "entrevista") {
			out = append(out, l)
			if len(out) == max {
				break
			}
		}
	}
	return out
}

func existe(p string) bool {
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// RegrasEmbutidas devolve as regras do executável (uso pela linha de comando).
func RegrasEmbutidas() *ebc.Regras {
	r, err := ebc.Interpretar(vbdownloader.RegrasPadrao)
	if err != nil {
		panic(err) // coberto por teste
	}
	return r
}
