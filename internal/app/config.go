package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// URL padrão das regras remotas (arquivo regras.json do repositório).
const RegrasURLPadrao = "https://raw.githubusercontent.com/erikldr/vb-downloader-2/main/regras.json"

// Config é o que a rádio configura (config.json na pasta de dados).
type Config struct {
	NomeEstacao    string `json:"nome_estacao"`
	PastaDestino   string `json:"pasta_destino"`
	NomeArquivo    string `json:"nome_arquivo"` // sem .mp3
	HoraInicio     string `json:"hora_inicio"`  // "HH:MM", horário de Brasília
	HoraLimite     string `json:"hora_limite"`
	IntervaloMin   int    `json:"intervalo_minutos"`
	DiasSemana     []int  `json:"dias_semana"` // 0=domingo ... 6=sábado
	HealthcheckURL string `json:"healthcheck_url"`
	RegrasURL      string `json:"regras_url"`
	Proxy          string `json:"proxy"`
	Porta          int    `json:"porta"`
}

// ConfigPadrao funciona sem nenhuma edição.
func ConfigPadrao() Config {
	pasta := filepath.Join(os.Getenv("HOME"), "VozDoBrasil")
	if runtime.GOOS == "windows" {
		pasta = `C:\VozDoBrasil`
	}
	return Config{
		PastaDestino: pasta,
		NomeArquivo:  "voz_do_brasil",
		HoraInicio:   "20:00",
		HoraLimite:   "23:00",
		IntervaloMin: 2,
		DiasSemana:   []int{1, 2, 3, 4, 5},
		RegrasURL:    RegrasURLPadrao,
		Porta:        8765,
	}
}

// completar preenche campos ausentes (arquivos de versões antigas).
func (c *Config) completar() {
	p := ConfigPadrao()
	if c.NomeArquivo == "" {
		c.NomeArquivo = p.NomeArquivo
	}
	if c.HoraInicio == "" {
		c.HoraInicio = p.HoraInicio
	}
	if c.HoraLimite == "" {
		c.HoraLimite = p.HoraLimite
	}
	if c.IntervaloMin == 0 {
		c.IntervaloMin = p.IntervaloMin
	}
	if c.DiasSemana == nil {
		c.DiasSemana = p.DiasSemana
	}
	if c.Porta == 0 {
		c.Porta = p.Porta
	}
}

// Normalizar limpa entradas comuns (espaços, ".mp3" digitado no nome).
func (c *Config) Normalizar() {
	c.NomeEstacao = strings.TrimSpace(c.NomeEstacao)
	c.PastaDestino = strings.TrimSpace(c.PastaDestino)
	c.NomeArquivo = strings.TrimSpace(c.NomeArquivo)
	if strings.HasSuffix(strings.ToLower(c.NomeArquivo), ".mp3") {
		c.NomeArquivo = strings.TrimSpace(c.NomeArquivo[:len(c.NomeArquivo)-4])
	}
	c.HealthcheckURL = strings.TrimRight(strings.TrimSpace(c.HealthcheckURL), "/")
	c.RegrasURL = strings.TrimSpace(c.RegrasURL)
	c.Proxy = strings.TrimSpace(c.Proxy)
}

// Validar devolve uma mensagem legível para o primeiro problema encontrado.
func (c Config) Validar() error {
	if c.PastaDestino == "" {
		return errors.New("informe a pasta de destino")
	}
	if !filepath.IsAbs(c.PastaDestino) {
		return errors.New("a pasta de destino precisa ser um caminho completo (ex.: C:\\VozDoBrasil ou \\\\servidor\\pasta)")
	}
	if c.NomeArquivo == "" || strings.ContainsAny(c.NomeArquivo, `<>:"/\|?*`) {
		return errors.New(`nome do arquivo inválido (não use < > : " / \ | ? *)`)
	}
	ini, err := hora(c.HoraInicio)
	if err != nil {
		return fmt.Errorf("hora de início: %w", err)
	}
	fim, err := hora(c.HoraLimite)
	if err != nil {
		return fmt.Errorf("hora limite: %w", err)
	}
	if fim <= ini {
		return errors.New("a hora limite precisa ser depois da hora de início")
	}
	if c.IntervaloMin < 1 || c.IntervaloMin > 60 {
		return errors.New("o intervalo deve ficar entre 1 e 60 minutos")
	}
	for _, d := range c.DiasSemana {
		if d < 0 || d > 6 {
			return errors.New("dia da semana inválido")
		}
	}
	for nome, u := range map[string]string{"endereço de monitoramento": c.HealthcheckURL, "endereço das regras": c.RegrasURL} {
		if u == "" {
			continue
		}
		if p, err := url.Parse(u); err != nil || p.Scheme != "https" || p.Host == "" {
			return fmt.Errorf("%s precisa começar com https://", nome)
		}
	}
	if c.Proxy != "" {
		if p, err := url.Parse(c.Proxy); err != nil || p.Host == "" {
			return errors.New("proxy inválido (ex.: http://10.0.0.1:3128)")
		}
	}
	if c.Porta < 1024 || c.Porta > 65535 {
		return errors.New("porta inválida")
	}
	return nil
}

// Janela devolve os horários de início e limite no dia informado.
func (c Config) Janela(dia time.Time) (ini, fim time.Time) {
	i, _ := hora(c.HoraInicio)
	f, _ := hora(c.HoraLimite)
	base := time.Date(dia.Year(), dia.Month(), dia.Day(), 0, 0, 0, 0, dia.Location())
	return base.Add(i), base.Add(f)
}

// DiaDeEdicao diz se o dia da semana está marcado.
func (c Config) DiaDeEdicao(dia time.Time) bool {
	for _, d := range c.DiasSemana {
		if time.Weekday(d) == dia.Weekday() {
			return true
		}
	}
	return false
}

// ArquivoFinal é o caminho completo do MP3 que a automação lê.
func (c Config) ArquivoFinal() string {
	return filepath.Join(c.PastaDestino, c.NomeArquivo+".mp3")
}

func hora(s string) (time.Duration, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("use o formato HH:MM (%q)", s)
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, nil
}

// CarregarConfig lê o config.json; se não existir, cria um com os padrões.
func CarregarConfig(caminho string) (Config, error) {
	b, err := os.ReadFile(caminho)
	if errors.Is(err, os.ErrNotExist) {
		c := ConfigPadrao()
		return c, SalvarConfig(caminho, c)
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("config.json inválido: %w", err)
	}
	c.completar()
	c.Normalizar()
	return c, nil
}

// SalvarConfig grava de forma atômica.
func SalvarConfig(caminho string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return gravarAtomico(caminho, b)
}

func gravarAtomico(caminho string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(caminho), 0o755); err != nil {
		return err
	}
	tmp := caminho + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, caminho)
}

// ImportarConfigAntiga lê o config.txt da versão 1 (Python), se existir:
// linha 1 = pasta, linha 2 = nome do arquivo.
func ImportarConfigAntiga() (Config, bool) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		return Config{}, false
	}
	b, err := os.ReadFile(filepath.Join(base, "erikrocha", "vb-downloader", "config.txt"))
	if err != nil {
		return Config{}, false
	}
	linhas := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	c := ConfigPadrao()
	if len(linhas) > 0 && strings.TrimSpace(linhas[0]) != "" {
		c.PastaDestino = strings.TrimSpace(linhas[0])
	}
	if len(linhas) > 1 && strings.TrimSpace(linhas[1]) != "" {
		c.NomeArquivo = strings.TrimSpace(linhas[1])
	}
	c.Normalizar()
	if c.Validar() != nil {
		return Config{}, false
	}
	return c, true
}
