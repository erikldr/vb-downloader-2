// vbd baixa automaticamente "A Voz do Brasil" para emissoras de rádio.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/erikldr/vb-downloader-2/internal/app"
	"github.com/erikldr/vb-downloader-2/internal/ebc"
	"github.com/erikldr/vb-downloader-2/internal/web"
)

// versao é definida no build: -ldflags "-X main.versao=2.0.0"
var versao = "2.0.0-dev"

const uso = `VB Downloader %s — download automático de "A Voz do Brasil"

Normalmente ele roda sozinho como serviço do Windows; a configuração e a
situação ficam em http://localhost:8765

Comandos:
  instalar      instala e configura o serviço do Windows (como administrador)
  desinstalar   remove o serviço
  iniciar       inicia o serviço
  parar         para o serviço
  executar      roda nesta janela, sem serviço (Ctrl+C para sair)
  baixar        baixa uma edição agora e sai
                  -data AAAA-MM-DD   (padrão: hoje)
                  -pasta CAMINHO     (padrão: a configurada)
                  -nome NOME         (padrão: o configurado)
  diagnostico   verifica pasta, internet, relógio e regras
  versao        mostra a versão
`

func main() {
	if eServico() {
		rodarServico()
		return
	}
	if len(os.Args) < 2 {
		fmt.Printf(uso, versao)
		esperarEnter()
		return
	}
	var err error
	switch cmd := strings.ToLower(strings.TrimLeft(os.Args[1], "-/")); cmd {
	case "instalar":
		err = instalar()
	case "desinstalar":
		err = desinstalar()
	case "iniciar":
		err = iniciar()
	case "parar":
		err = parar()
	case "executar":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		err = rodar(ctx, true)
	case "baixar":
		err = baixar(os.Args[2:])
	case "diagnostico", "diagnóstico":
		err = diagnostico()
	case "versao", "versão", "version":
		fmt.Println(versao)
	case "ajuda", "help", "h", "?":
		fmt.Printf(uso, versao)
	default:
		err = fmt.Errorf("comando desconhecido: %s (use \"vbd ajuda\")", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Erro:", err)
		os.Exit(1)
	}
}

// rodar é o programa completo: agendador + tela local.
func rodar(ctx context.Context, console bool) error {
	a, err := app.Novo(versao, console)
	if err != nil {
		return err
	}
	defer a.Log.Fechar()
	go web.Servir(ctx, a)
	a.Rodar(ctx)
	return nil
}

func baixar(args []string) error {
	fs := flag.NewFlagSet("baixar", flag.ContinueOnError)
	data := fs.String("data", "", "AAAA-MM-DD")
	pasta := fs.String("pasta", "", "pasta de destino")
	nome := fs.String("nome", "", "nome do arquivo sem .mp3")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg := app.ConfigPadrao()
	if c, err := app.CarregarConfig(filepath.Join(app.PastaDados(), "config.json")); err == nil {
		cfg = c
	}
	if *pasta != "" {
		cfg.PastaDestino = *pasta
	}
	if *nome != "" {
		cfg.NomeArquivo = strings.TrimSuffix(*nome, ".mp3")
	}
	rel := &ebc.Relogio{}
	dia := rel.Agora()
	if *data != "" {
		d, err := time.ParseInLocation("2006-01-02", *data, ebc.BRT)
		if err != nil {
			return fmt.Errorf("data inválida (use AAAA-MM-DD): %s", *data)
		}
		dia = d
	}
	if err := os.MkdirAll(cfg.PastaDestino, 0o755); err != nil {
		return err
	}
	c, err := ebc.NovoCliente(rel, cfg.Proxy, versao)
	if err != nil {
		return err
	}
	fmt.Printf("Procurando a edição de %s…\n", dia.Format("02/01/2006"))
	final := cfg.ArquivoFinal()
	res, err := app.BaixarEdicao(context.Background(), c, app.RegrasEmbutidas(), dia, cfg.PastaDestino, filepath.Base(final),
		func(f string, a ...any) { fmt.Printf(f+"\n", a...) })
	if err != nil {
		return err
	}
	if err := ebc.Publicar(res.Parcial, final); err != nil {
		return err
	}
	fmt.Printf("Pronto: %s (%.1f MB)\nOrigem: %s\nSHA-256: %s\n", final, float64(res.Bytes)/(1<<20), res.URL, res.SHA256)
	return nil
}

func diagnostico() error {
	a, err := app.Novo(versao, false)
	if err != nil {
		return err
	}
	defer a.Log.Fechar()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	problemas := 0
	for _, it := range a.Diagnosticar(ctx) {
		marca := "  ok  "
		switch it.Situacao {
		case "erro":
			marca, problemas = "ERRO  ", problemas+1
		case "aviso":
			marca = "AVISO "
		}
		fmt.Printf("%s %-28s %s\n", marca, it.Nome, it.Detalhe)
	}
	if problemas > 0 {
		return fmt.Errorf("%d problema(s) encontrado(s)", problemas)
	}
	return nil
}

func esperarEnter() {
	fmt.Print("\nPressione Enter para fechar.")
	bufio.NewReader(os.Stdin).ReadString('\n')
}
