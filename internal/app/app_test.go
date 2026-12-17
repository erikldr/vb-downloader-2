package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	vbdownloader "github.com/erikldr/vb-downloader-2"
	"github.com/erikldr/vb-downloader-2/internal/ebc"
)

// cenario monta um App falando com uma "EBC" e um "healthchecks" falsos.
type cenario struct {
	a        *App
	agora    time.Time
	publicar atomic.Bool // a EBC já publicou o arquivo?
	pedidos  atomic.Int32
	mu       sync.Mutex
	avisos   []string
	avisou   chan struct{}
}

func novoCenario(t *testing.T, agora time.Time) *cenario {
	t.Helper()
	antes := ebc.HostPermitido
	ebc.HostPermitido = func(string) bool { return true }
	t.Cleanup(func() { ebc.HostPermitido = antes })
	t.Setenv("VBD_DADOS", t.TempDir())

	c := &cenario{agora: agora, avisou: make(chan struct{}, 20)}
	audio := append([]byte("ID3"), bytes.Repeat([]byte{1}, 4000)...)
	ebcFalsa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.pedidos.Add(1)
		switch {
		case r.URL.Path == "/programa":
			if c.publicar.Load() {
				fmt.Fprintf(w, `<a href="http://%s/a/09-12-26-a-voz-do-brasil.mp3">baixar</a>`, r.Host)
			}
		case r.URL.Path == "/a/09-12-26-a-voz-do-brasil.mp3" && c.publicar.Load():
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write(audio)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ebcFalsa.Close)
	hc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c.mu.Lock()
		c.avisos = append(c.avisos, r.URL.Path+" "+string(b))
		c.mu.Unlock()
		c.avisou <- struct{}{}
	}))
	t.Cleanup(hc.Close)

	a, err := Novo("teste", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Log.Fechar)
	a.agora = func() time.Time { return c.agora }
	r, err := ebc.Interpretar([]byte(strings.Replace(string(vbdownloader.RegrasPadrao),
		`"https://radiogov.ebc.com.br/programas/a-voz-do-brasil"`, `"`+ebcFalsa.URL+`/programa"`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	r.TamanhoMinimoMB = 0.001
	r.Paginas = []string{ebcFalsa.URL + "/programa"}                               // nunca a EBC real
	r.Modelos = []string{ebcFalsa.URL + "/a/{DD}-{MM}-{AAAA}-a-voz-do-brasil.mp3"} // nunca a EBC real
	a.regras.atuais = r
	a.cfg.PastaDestino = filepath.Join(t.TempDir(), "saida")
	a.cfg.HealthcheckURL = hc.URL + "/ping"
	a.cfg.RegrasURL = ""
	c.a = a
	return c
}

func (c *cenario) esperarAviso(t *testing.T) string {
	t.Helper()
	select {
	case <-c.avisou:
	case <-time.After(5 * time.Second):
		t.Fatal("nenhum aviso enviado ao monitoramento")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.avisos[len(c.avisos)-1]
}

func quarta(h, m int) time.Time { return time.Date(2026, 12, 9, h, m, 0, 0, ebc.BRT) }

func TestFluxoCompletoDoDia(t *testing.T) {
	c := novoCenario(t, quarta(19, 0))
	ctx := context.Background()

	c.a.ciclo(ctx, false) // antes do início: nada
	if c.pedidos.Load() != 0 {
		t.Fatal("tentou antes do horário de início")
	}
	if s := c.a.Situacao(); s.Tipo != "aguardando" {
		t.Errorf("situação antes do início = %s", s.Tipo)
	}

	c.agora = quarta(20, 30) // na janela, ainda não publicado
	c.a.ciclo(ctx, false)
	if c.a.Estado().UltimoErro == "" || c.a.Estado().UltimoDia != "" {
		t.Fatalf("estado após falha: %+v", c.a.Estado())
	}
	if !strings.Contains(c.a.Estado().UltimoErro, "ainda não tem a edição de 09/12/2026") {
		t.Errorf("erro pouco claro: %s", c.a.Estado().UltimoErro)
	}
	n := c.pedidos.Load()
	c.agora = quarta(20, 31) // antes do intervalo de 2 min: não repete
	c.a.ciclo(ctx, false)
	if c.pedidos.Load() != n {
		t.Error("repetiu antes do intervalo")
	}

	c.publicar.Store(true)
	c.agora = quarta(21, 1)
	c.a.ciclo(ctx, false)
	est := c.a.Estado()
	if est.UltimoDia != "2026-12-09" || est.UltimoErro != "" {
		t.Fatalf("não concluiu: %+v", est)
	}
	if b, err := os.ReadFile(c.a.Config().ArquivoFinal()); err != nil || len(b) != 4003 {
		t.Fatalf("arquivo final: %d bytes, %v", len(b), err)
	}
	if aviso := c.esperarAviso(t); !strings.HasPrefix(aviso, "/ping ") || !strings.Contains(aviso, "baixada") {
		t.Errorf("aviso de sucesso: %q", aviso)
	}
	if s := c.a.Situacao(); s.Tipo != "ok" {
		t.Errorf("situação depois do download = %s", s.Tipo)
	}

	n = c.pedidos.Load()
	c.agora = quarta(22, 0)
	c.a.ciclo(ctx, false)
	if c.pedidos.Load() != n {
		t.Error("baixou de novo depois de concluir")
	}
}

func TestAvisaFalhaUmaVezNoLimite(t *testing.T) {
	c := novoCenario(t, quarta(22, 58))
	ctx := context.Background()
	c.a.ciclo(ctx, false)
	c.agora = quarta(23, 1)
	c.a.ciclo(ctx, false)
	if aviso := c.esperarAviso(t); !strings.HasPrefix(aviso, "/ping/fail") || !strings.Contains(aviso, "Último erro") {
		t.Fatalf("aviso de falha: %q", aviso)
	}
	c.agora = quarta(23, 30)
	c.a.ciclo(ctx, false)
	select {
	case <-c.avisou:
		t.Fatal("avisou a falha duas vezes")
	case <-time.After(300 * time.Millisecond):
	}
	if s := c.a.Situacao(); s.Tipo != "erro" {
		t.Errorf("situação = %s", s.Tipo)
	}
}

func TestPCLigadoDepoisDoLimiteAindaTenta(t *testing.T) {
	c := novoCenario(t, quarta(23, 40))
	c.publicar.Store(true)
	c.a.ciclo(context.Background(), false)
	if c.a.Estado().UltimoDia != "2026-12-09" {
		t.Fatalf("deveria ter feito uma tentativa: %+v", c.a.Estado())
	}
}

func TestFimDeSemanaNaoTenta(t *testing.T) {
	c := novoCenario(t, time.Date(2026, 12, 12, 21, 0, 0, 0, ebc.BRT)) // sábado
	c.publicar.Store(true)
	c.a.ciclo(context.Background(), false)
	if c.pedidos.Load() != 0 {
		t.Fatal("tentou no sábado")
	}
	c.a.ciclo(context.Background(), true) // manual ignora o dia
	if c.pedidos.Load() == 0 {
		t.Fatal("download manual não tentou")
	}
}

func TestArquivoEmUsoFicaPendente(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("bloqueio de arquivo aberto é comportamento do Windows")
	}
	c := novoCenario(t, quarta(21, 0))
	c.publicar.Store(true)
	final := c.a.Config().ArquivoFinal()
	os.MkdirAll(filepath.Dir(final), 0o755)
	os.WriteFile(final, []byte("antigo"), 0o644)
	f, err := os.Open(final) // simula a automação tocando o arquivo
	if err != nil {
		t.Fatal(err)
	}
	c.a.ciclo(context.Background(), false)
	if err := os.Rename(final, final); err == nil && c.a.Estado().PendenteDia == "" && c.a.Estado().UltimoDia == "2026-12-09" {
		f.Close()
		t.Skip("este Windows permitiu substituir o arquivo aberto")
	}
	if c.a.Estado().PendenteDia != "2026-12-09" {
		f.Close()
		t.Fatalf("deveria ficar pendente: %+v", c.a.Estado())
	}
	f.Close()
	n := c.pedidos.Load()
	c.agora = quarta(21, 3)
	c.a.ciclo(context.Background(), false)
	if c.a.Estado().UltimoDia != "2026-12-09" || c.pedidos.Load() != n {
		t.Fatalf("deveria só publicar o pendente, sem baixar de novo: %+v", c.a.Estado())
	}
}

func TestConfigValidacao(t *testing.T) {
	c := ConfigPadrao()
	if err := c.Validar(); err != nil {
		t.Fatalf("padrão inválido: %v", err)
	}
	c.NomeArquivo = " voz.MP3 "
	c.Normalizar()
	if c.NomeArquivo != "voz" {
		t.Errorf("nome normalizado = %q", c.NomeArquivo)
	}
	ruins := []func(*Config){
		func(c *Config) { c.PastaDestino = "relativa" },
		func(c *Config) { c.NomeArquivo = "a/b" },
		func(c *Config) { c.HoraLimite = "19:00" },
		func(c *Config) { c.HoraInicio = "25:00" },
		func(c *Config) { c.HealthcheckURL = "http://inseguro" },
		func(c *Config) { c.IntervaloMin = 0 },
	}
	for i, f := range ruins {
		c := ConfigPadrao()
		f(&c)
		if c.Validar() == nil {
			t.Errorf("caso %d deveria ser inválido", i)
		}
	}
}

func TestRegrasRemotasNaoRegridem(t *testing.T) {
	t.Setenv("VBD_DADOS", t.TempDir())
	a, err := Novo("teste", false)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Log.Fechar()
	embutida := RegrasEmbutidas().Versao
	versao := fmt.Sprintf(`"versao": %d`, embutida)
	velha := strings.Replace(string(vbdownloader.RegrasPadrao), versao, fmt.Sprintf(`"versao": %d`, embutida-1), 1)
	nova := strings.Replace(string(vbdownloader.RegrasPadrao), versao, fmt.Sprintf(`"versao": %d`, embutida+5), 1)
	var corpo atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, corpo.Load().(string)) }))
	defer srv.Close()

	corpo.Store(velha)
	a.regras.atualizar(context.Background(), srv.Client(), srv.URL)
	if v, _, _ := a.RegrasInfo(); v != embutida {
		t.Fatalf("aceitou regras inválidas/antigas: versão %d", v)
	}
	corpo.Store(nova)
	if err := a.regras.atualizar(context.Background(), srv.Client(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if v, origem, _ := a.RegrasInfo(); v != embutida+5 || origem != "remotas" {
		t.Fatalf("não aplicou a nova: %d %s", v, origem)
	}
	// Reinício: carrega do cache.
	g := novoGerenciadorRegras(a.caminho("regras-cache.json"), a.Log)
	if v, origem, _ := g.info(); v != embutida+5 || origem != "cache" {
		t.Fatalf("cache: %d %s", v, origem)
	}
}
