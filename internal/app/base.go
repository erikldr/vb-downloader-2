package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// PastaDados é onde ficam config, estado, cache e logs.
// Pode ser trocada pela variável VBD_DADOS (útil para testes).
func PastaDados() string {
	if p := os.Getenv("VBD_DADOS"); p != "" {
		return p
	}
	if runtime.GOOS == "windows" {
		base := os.Getenv("ProgramData")
		if base == "" {
			base = `C:\ProgramData`
		}
		return filepath.Join(base, "VBDownloader")
	}
	if os.Geteuid() == 0 {
		return "/var/lib/vb-downloader"
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share", "vb-downloader")
}

// ---------- estado ----------

// Estado é o que precisa sobreviver a reinícios do PC.
type Estado struct {
	UltimoDia     string    `json:"ultimo_dia"` // AAAA-MM-DD da última edição publicada
	UltimoHorario time.Time `json:"ultimo_horario"`
	UltimaURL     string    `json:"ultima_url"`
	UltimoBytes   int64     `json:"ultimo_bytes"`
	UltimoSHA256  string    `json:"ultimo_sha256"`

	PendenteDia     string `json:"pendente_dia"` // baixado mas não publicado (arquivo em uso)
	PendenteParcial string `json:"pendente_parcial"`
	PendenteURL     string `json:"pendente_url"`
	PendenteBytes   int64  `json:"pendente_bytes"`
	PendenteSHA256  string `json:"pendente_sha256"`

	UltimaTentativa time.Time `json:"ultima_tentativa"`
	UltimoErro      string    `json:"ultimo_erro"`
	FalhaAvisadaDia string    `json:"falha_avisada_dia"`
	FolgaAvisadaDia string    `json:"folga_avisada_dia"`
}

func carregarEstado(caminho string) Estado {
	var e Estado
	if b, err := os.ReadFile(caminho); err == nil {
		_ = json.Unmarshal(b, &e)
	}
	return e
}

func salvarEstado(caminho string, e Estado) error {
	b, _ := json.MarshalIndent(e, "", "  ")
	return gravarAtomico(caminho, b)
}

// ---------- log ----------

// Log grava em arquivo com rotação (5 MB x 4) e, no modo console, na tela.
type Log struct {
	mu      sync.Mutex
	caminho string
	f       *os.File
	tam     int64
	console io.Writer
	agora   func() time.Time
}

const logMax = 5 << 20

func abrirLog(caminho string, console io.Writer, agora func() time.Time) (*Log, error) {
	if err := os.MkdirAll(filepath.Dir(caminho), 0o755); err != nil {
		return nil, err
	}
	l := &Log{caminho: caminho, console: console, agora: agora}
	return l, l.abrir()
}

func (l *Log) abrir() error {
	f, err := os.OpenFile(l.caminho, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	st, _ := f.Stat()
	l.f, l.tam = f, st.Size()
	return nil
}

func (l *Log) girar() {
	l.f.Close()
	for i := 3; i >= 1; i-- {
		os.Rename(fmt.Sprintf("%s.%d", l.caminho, i), fmt.Sprintf("%s.%d", l.caminho, i+1))
	}
	os.Remove(l.caminho + ".4")
	os.Rename(l.caminho, l.caminho+".1")
	_ = l.abrir()
}

func (l *Log) escrever(nivel, formato string, args ...any) {
	linha := fmt.Sprintf("%s %-5s %s\n", l.agora().Format("2006-01-02 15:04:05"), nivel, fmt.Sprintf(formato, args...))
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.console != nil {
		io.WriteString(l.console, linha)
	}
	if l.f == nil {
		return
	}
	if l.tam+int64(len(linha)) > logMax {
		l.girar()
	}
	n, _ := l.f.WriteString(linha)
	l.tam += int64(n)
}

func (l *Log) Info(f string, a ...any)  { l.escrever("INFO", f, a...) }
func (l *Log) Aviso(f string, a ...any) { l.escrever("AVISO", f, a...) }
func (l *Log) Erro(f string, a ...any)  { l.escrever("ERRO", f, a...) }

// Fim devolve os últimos bytes do log (para a tela).
func (l *Log) Fim(max int64) string {
	f, err := os.Open(l.caminho)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, _ := f.Stat()
	ini := st.Size() - max
	if ini < 0 {
		ini = 0
	}
	f.Seek(ini, io.SeekStart)
	b, _ := io.ReadAll(f)
	if ini > 0 {
		if i := indexByte(b, '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return string(b)
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

func (l *Log) Fechar() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

var errSemConfig = errors.New("pasta de destino não configurada")
