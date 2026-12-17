package ebc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	vbdownloader "github.com/erikldr/vb-downloader-2"
)

func dia(a, m, d int) time.Time { return time.Date(a, time.Month(m), d, 21, 0, 0, 0, BRT) }

func TestRegrasPadraoValidas(t *testing.T) {
	r, err := Interpretar(vbdownloader.RegrasPadrao)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Expandir(dia(2026, 12, 9))
	want := "https://audios.ebc.com.br/radiogov/2026/12/09-12-26-a-voz-do-brasil.mp3"
	if got[0] != want {
		t.Fatalf("primeiro modelo = %s, quero %s", got[0], want)
	}
	if !strings.Contains(r.Expandir(dia(2026, 3, 5))[1], "/2026/03/5-03-26-") {
		t.Fatalf("modelo sem zero à esquerda errado: %s", r.Expandir(dia(2026, 3, 5))[1])
	}
}

func TestDataDoNome(t *testing.T) {
	r, _ := Interpretar(vbdownloader.RegrasPadrao)
	casos := map[string]string{
		"09-12-26-a-voz-do-brasil.mp3":   "2026-12-09",
		"9-12-26-a-voz-do-brasil.mp3":    "2026-12-09",
		"09-12-2026-a-voz-do-brasil.mp3": "2026-12-09",
		"a-voz-do-brasil-1-2-2027.mp3":   "2027-02-01",
	}
	for nome, want := range casos {
		d, ok := r.dataDoNome(nome)
		if !ok || d.Format("2006-01-02") != want {
			t.Errorf("%s: %v %v, quero %s", nome, d, ok, want)
		}
	}
	for _, nome := range []string{"31-02-26-a-voz-do-brasil.mp3", "a-voz-do-brasil.mp3"} {
		if _, ok := r.dataDoNome(nome); ok {
			t.Errorf("%s não deveria ter data", nome)
		}
	}
}

// servidorFalso imita a EBC: uma página com links e os arquivos.
func servidorFalso(t *testing.T, arquivos map[string][]byte, pagina func(base string) string) (*httptest.Server, *Regras) {
	t.Helper()
	antes := HostPermitido
	HostPermitido = func(string) bool { return true }
	t.Cleanup(func() { HostPermitido = antes })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/programa" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, pagina("http://"+r.Host))
			return
		}
		if b, ok := arquivos[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	regras := fmt.Sprintf(`{"versao":1,"paginas":[%q],
	  "regex_link":"https?://[a-zA-Z0-9.:-]+/[^\"'\\s<>]+?\\.mp3",
	  "regex_data":"(?:^|[^0-9])(?P<d>[0-9]{1,2})-(?P<m>[0-9]{1,2})-(?P<a>[0-9]{4}|[0-9]{2})(?:[^0-9]|$)",
	  "exigir":["voz-do-brasil"],"excluir":["entrevista"],
	  "modelos":[%q],"tamanho_minimo_mb":0.001}`,
		srv.URL+"/programa", srv.URL+"/r/{AAAA}/{MM}/{DD}-{MM}-{AAAA}-a-voz-do-brasil.mp3")
	r, err := Interpretar([]byte(regras))
	if err != nil {
		t.Fatal(err)
	}
	return srv, r
}

func mp3(n int) []byte { return append([]byte("ID3"), bytes.Repeat([]byte{0}, n)...) }

func TestDescobrirPrefereLinkDaPaginaDoDia(t *testing.T) {
	srv, r := servidorFalso(t, nil, func(b string) string {
		return `<a class="btn_voz-do-brasil" href="` + b + `/r/2026/12/08-12-26-a-voz-do-brasil.mp3">ontem</a>
		<a href="` + b + `/r/2026/12/09-12-26-entrevista-ministro-a-voz-do-brasil.mp3">entrevista</a>
		<a href="` + b + `/r/2026/12/09-12-26-a-voz-do-brasil.mp3?x=1&amp;y=2">hoje</a>`
	})
	d := Descobrir(context.Background(), srv.Client(), r, dia(2026, 12, 9))
	if len(d.Candidatos) != 2 {
		t.Fatalf("candidatos = %+v", d.Candidatos)
	}
	if d.Candidatos[0].Origem != "página" || !strings.HasSuffix(d.Candidatos[0].URL, "/09-12-26-a-voz-do-brasil.mp3") {
		t.Errorf("primeiro candidato errado: %+v", d.Candidatos[0])
	}
	if d.Candidatos[1].Origem != "modelo" {
		t.Errorf("segundo deveria ser modelo: %+v", d.Candidatos[1])
	}
	if len(d.LinksVistos) != 3 {
		t.Errorf("links vistos = %v", d.LinksVistos)
	}
}

// Em 16/12/2026 a EBC só publicou o link de download do site, com sufixo -1
// no item e sem o .mp3 em audios.ebc.com.br.
func TestDescobrirLinkDeDownloadDoSite(t *testing.T) {
	padrao, err := Interpretar(vbdownloader.RegrasPadrao)
	if err != nil {
		t.Fatal(err)
	}
	srv, r := servidorFalso(t, nil, func(b string) string {
		return `<a class="link-noticia fullwidth" href="` + b + `/programas/a-voz-do-brasil-download/16-12-2026-1">hoje</a>
		<a download="" class="download-btn" href="` + b + `/programas/a-voz-do-brasil-download/16-12-2026-1/@@download/file">baixar</a>
		<a download="" class="download-btn" href="` + b + `/programas/a-voz-do-brasil-download/15-12-2026/@@download/file">ontem</a>
		<a href="` + b + `/programas/a-voz-do-brasil-download/16-12-2026-entrevista-ministro/@@download/file">entrevista</a>`
	})
	r.reLink = padrao.reLink
	d := Descobrir(context.Background(), srv.Client(), r, dia(2026, 12, 16))
	if len(d.Candidatos) < 1 || d.Candidatos[0].Origem != "página" ||
		!strings.HasSuffix(d.Candidatos[0].URL, "/16-12-2026-1/@@download/file") {
		t.Fatalf("candidatos = %+v", d.Candidatos)
	}
	for _, c := range d.Candidatos[1:] {
		if c.Origem == "página" {
			t.Errorf("link a mais aceito: %+v", c)
		}
	}
}

func TestModelosCobremSufixoDoSite(t *testing.T) {
	r, _ := Interpretar(vbdownloader.RegrasPadrao)
	want := "https://radiogov.ebc.com.br/programas/a-voz-do-brasil-download/16-12-2026-1/@@download/file"
	for _, u := range r.Expandir(dia(2026, 12, 16)) {
		if u == want {
			return
		}
	}
	t.Fatalf("nenhum modelo gera %s", want)
}

func TestDescobrirComPaginaForaDoAr(t *testing.T) {
	srv, r := servidorFalso(t, nil, func(string) string { return "" })
	r.Paginas = []string{srv.URL + "/nao-existe"}
	d := Descoberta{}
	d = Descobrir(context.Background(), srv.Client(), r, dia(2026, 12, 9))
	if len(d.ErrosPagina) != 1 || len(d.Candidatos) != 1 || d.Candidatos[0].Origem != "modelo" {
		t.Fatalf("esperava cair nos modelos: %+v", d)
	}
}

func TestBaixarEPublicar(t *testing.T) {
	srv, _ := servidorFalso(t, map[string][]byte{
		"/bom.mp3":     mp3(5000),
		"/pequeno.mp3": mp3(10),
		"/falso.mp3":   []byte("<html>erro</html>....................................."),
	}, func(string) string { return "" })
	pasta := t.TempDir()
	c := srv.Client()

	res, err := Baixar(context.Background(), c, srv.URL+"/bom.mp3", pasta, "vb.mp3", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if res.Bytes != 5003 || len(res.SHA256) != 64 {
		t.Errorf("resultado: %+v", res)
	}
	final := pasta + "/vb.mp3"
	os.WriteFile(final, []byte("antigo"), 0o644)
	if err := Publicar(res.Parcial, final); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(final); len(b) != 5003 {
		t.Errorf("arquivo final com %d bytes", len(b))
	}

	if _, err := Baixar(context.Background(), c, srv.URL+"/nada.mp3", pasta, "x.mp3", 1000); !errors.Is(err, ErrNaoEncontrado) {
		t.Errorf("404: %v", err)
	}
	if _, err := Baixar(context.Background(), c, srv.URL+"/pequeno.mp3", pasta, "x.mp3", 1000); err == nil {
		t.Error("arquivo pequeno aceito")
	}
	if _, err := Baixar(context.Background(), c, srv.URL+"/falso.mp3", pasta, "x.mp3", 10); err == nil {
		t.Error("conteúdo que não é MP3 aceito")
	}
	if _, err := os.Stat(pasta + "/x.mp3.part"); !os.IsNotExist(err) {
		t.Error("ficou .part de download falho")
	}
}

func TestBaixarIncompleto(t *testing.T) {
	antes := HostPermitido
	HostPermitido = func(string) bool { return true }
	defer func() { HostPermitido = antes }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100000")
		w.Write(mp3(500))
	}))
	defer srv.Close()
	if _, err := Baixar(context.Background(), srv.Client(), srv.URL+"/a.mp3", t.TempDir(), "a.mp3", 10); err == nil {
		t.Fatal("download truncado aceito")
	}
}

func TestRelogioCorrigeDesvioGrande(t *testing.T) {
	var r Relogio
	agora := time.Now()
	r.observar(agora.Add(-10*time.Minute).UTC().Format(http.TimeFormat), agora, agora)
	if d := time.Until(r.Agora()); d > -9*time.Minute || d < -11*time.Minute {
		t.Errorf("desvio não aplicado: %v", d)
	}
	r.observar(agora.Add(5*time.Second).UTC().Format(http.TimeFormat), agora, agora)
	if d := time.Until(r.Agora()); d > time.Second || d < -time.Second {
		t.Errorf("desvio pequeno deveria ser ignorado: %v", d)
	}
}

func TestRegrasRecusamHostForaDaEBC(t *testing.T) {
	_, err := Interpretar([]byte(`{"versao":2,"regex_link":"x","regex_data":"(?P<d>1)(?P<m>2)(?P<a>3)","modelos":["https://exemplo.com/{DD}.mp3"]}`))
	if err == nil {
		t.Fatal("aceitou modelo fora da EBC")
	}
}
