package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/erikldr/vb-downloader-2/internal/ebc"
)

// Situacao resume o dia para a tela inicial.
type Situacao struct {
	Agora   time.Time
	Tipo    string // ok, aguardando, tentando, baixando, erro, folga
	Titulo  string
	Detalhe string
	Estado  Estado
	Arquivo string
	Info    string // tamanho e data do arquivo atual
}

// Situacao calcula o que mostrar agora.
func (a *App) Situacao() Situacao {
	cfg := a.Config()
	agora := a.agora()
	hoje := agora.Format("2006-01-02")
	est := a.Estado()
	s := Situacao{Agora: agora, Estado: est, Arquivo: cfg.ArquivoFinal()}

	if st, err := os.Stat(s.Arquivo); err == nil {
		s.Info = fmt.Sprintf("%.1f MB, gravado em %s", float64(st.Size())/(1<<20), st.ModTime().In(ebc.BRT).Format("02/01/2006 15:04"))
	} else {
		s.Info = "ainda não existe"
	}
	ini, fim := cfg.Janela(agora)
	tentouHoje := est.UltimaTentativa.In(ebc.BRT).Format("2006-01-02") == hoje
	ultimoErro := ""
	if tentouHoje {
		ultimoErro = est.UltimoErro
	}

	switch {
	case a.Baixando():
		s.Tipo, s.Titulo = "baixando", "Baixando a edição de hoje…"
	case est.UltimoDia == hoje:
		s.Tipo, s.Titulo = "ok", "Edição de hoje baixada às "+est.UltimoHorario.In(ebc.BRT).Format("15:04")
		s.Detalhe = est.UltimaURL
	case est.PendenteDia == hoje:
		s.Tipo, s.Titulo = "erro", "Baixado, mas o arquivo antigo está em uso"
		s.Detalhe = "Vou tentar substituir de novo a cada " + plural(cfg.IntervaloMin, "minuto") + ". " + ultimoErro
	case !cfg.DiaDeEdicao(agora):
		s.Tipo, s.Titulo = "folga", "Hoje não é dia de edição"
	case a.regras.atual().DiaSemEdicao(agora):
		s.Tipo, s.Titulo = "folga", "Hoje não há edição (feriado marcado nas regras)"
	case agora.Before(ini):
		s.Tipo, s.Titulo = "aguardando", "Aguardando "+cfg.HoraInicio+" para começar a procurar"
		if tentouHoje {
			s.Detalhe = "Tentativa manual às " + est.UltimaTentativa.In(ebc.BRT).Format("15:04") + ": " + ultimoErro
		}
	case agora.After(fim) && tentouHoje:
		s.Tipo, s.Titulo = "erro", "Não consegui baixar a edição de hoje"
		s.Detalhe = ultimoErro
	default:
		s.Tipo, s.Titulo = "tentando", fmt.Sprintf("Procurando a edição de hoje (a cada %s, até %s)", plural(cfg.IntervaloMin, "minuto"), cfg.HoraLimite)
		if tentouHoje {
			s.Detalhe = "Última tentativa às " + est.UltimaTentativa.In(ebc.BRT).Format("15:04") + ": " + ultimoErro
		}
	}
	return s
}

func plural(n int, s string) string {
	if n == 1 {
		return "1 " + s
	}
	return fmt.Sprintf("%d %ss", n, s)
}

// ItemDiag é uma linha do diagnóstico.
type ItemDiag struct {
	Nome     string
	Situacao string // ok, aviso, erro
	Detalhe  string
}

// Diagnosticar verifica tudo o que costuma dar errado numa instalação nova.
func (a *App) Diagnosticar(ctx context.Context) []ItemDiag {
	cfg := a.Config()
	var itens []ItemDiag
	add := func(nome, sit, f string, args ...any) {
		itens = append(itens, ItemDiag{nome, sit, fmt.Sprintf(f, args...)})
	}

	if err := cfg.Validar(); err != nil {
		add("Configuração", "erro", "%v", err)
	} else {
		add("Configuração", "ok", "%s, das %s às %s", cfg.ArquivoFinal(), cfg.HoraInicio, cfg.HoraLimite)
	}

	// Pasta: criar, gravar e apagar um arquivo de teste.
	if err := testarGravacao(cfg.PastaDestino); err != nil {
		add("Pasta de destino", "erro", "%v%s", err, dicaPasta(cfg.PastaDestino))
	} else {
		add("Pasta de destino", "ok", "gravação funcionando em %s", cfg.PastaDestino)
	}
	if livre, tipo, err := infoDisco(cfg.PastaDestino); err == nil {
		sit := "ok"
		if livre < 500<<20 {
			sit = "erro"
		}
		add("Espaço livre", sit, "%.1f GB livres (disco %s)", float64(livre)/(1<<30), tipo)
	}

	// EBC: página acessível e relógio.
	if c, err := a.Cliente(); err != nil {
		add("Conexão com a EBC", "erro", "%v", err)
	} else {
		regras := a.regras.atual()
		ini := time.Now()
		d := ebc.Descobrir(ctx, c, regras, a.agora())
		switch {
		case len(regras.Paginas) > 0 && len(d.ErrosPagina) == len(regras.Paginas):
			add("Conexão com a EBC", "erro", "%s (verifique internet, firewall ou proxy)", strings.Join(d.ErrosPagina, "; "))
		default:
			add("Conexão com a EBC", "ok", "página respondeu em %s, %d links de áudio", time.Since(ini).Round(time.Millisecond), len(d.LinksVistos))
			if l := linksDoPrograma(d.LinksVistos, 1); len(l) > 0 {
				add("Edição mais recente publicada", "ok", "%s", l[0])
			}
		}
	}
	if desvio, quando := a.Relogio.Desvio(); !quando.IsZero() {
		if desvio > time.Minute || desvio < -time.Minute {
			add("Relógio do PC", "aviso", "o relógio está %s errado; o programa corrige sozinho usando a hora da EBC", abs(desvio))
		} else {
			add("Relógio do PC", "ok", "certo (diferença de %s)", abs(desvio))
		}
	}
	if _, off := time.Now().Zone(); off != -3*3600 {
		add("Fuso horário do PC", "aviso", "o PC não está no horário de Brasília (UTC%+d); sem problema, o programa usa Brasília de qualquer forma", off/3600)
	}

	v, origem, quando := a.RegrasInfo()
	det := fmt.Sprintf("versão %d (%s)", v, origem)
	if !quando.IsZero() {
		det += ", atualizadas em " + quando.In(ebc.BRT).Format("02/01 15:04")
	}
	add("Regras de busca", "ok", "%s", det)

	if cfg.HealthcheckURL == "" {
		add("Alertas", "aviso", "monitoramento não configurado: ninguém será avisado se o download falhar")
	} else {
		add("Alertas", "ok", "avisos enviados para %s", cfg.HealthcheckURL)
	}
	return itens
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func testarGravacao(pasta string) error {
	if pasta == "" {
		return errSemConfig
	}
	if err := os.MkdirAll(pasta, 0o755); err != nil {
		return err
	}
	teste := filepath.Join(pasta, ".vbd-teste")
	if err := os.WriteFile(teste, []byte("teste"), 0o644); err != nil {
		return err
	}
	return os.Remove(teste)
}

// dicaPasta explica os dois problemas clássicos de serviço do Windows.
func dicaPasta(pasta string) string {
	vol := filepath.VolumeName(pasta)
	if strings.HasPrefix(vol, `\\`) {
		return ". Dica: pastas de rede precisam que o serviço rode com um usuário que tenha acesso a elas " +
			"(services.msc → VB Downloader → Propriedades → Logon)."
	}
	if len(vol) == 2 && vol[1] == ':' {
		if _, tipo, err := infoDisco(pasta); err == nil && (tipo == "inexistente" || tipo == "de rede") {
			return fmt.Sprintf(". Dica: a unidade %s parece ser mapeada; unidades mapeadas não existem para serviços. "+
				`Use o caminho de rede completo (ex.: \\servidor\pasta).`, vol)
		}
	}
	return ""
}
