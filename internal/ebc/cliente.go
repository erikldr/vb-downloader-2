package ebc

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Relogio dá a hora certa de Brasília mesmo com o relógio do PC errado:
// mede a diferença para o cabeçalho Date dos servidores da EBC.
type Relogio struct {
	mu       sync.Mutex
	desvio   time.Duration // quanto somar à hora do PC
	medido   time.Duration // última diferença medida (mesmo se pequena)
	medidoEm time.Time
}

// Diferenças menores que isso são ruído de rede e precisão do cabeçalho.
const desvioMinimo = time.Minute

// Agora devolve a hora corrigida, no fuso de Brasília.
func (r *Relogio) Agora() time.Time {
	r.mu.Lock()
	d := r.desvio
	r.mu.Unlock()
	return time.Now().Add(d).In(BRT)
}

// Desvio devolve a última diferença medida entre o PC e a EBC.
func (r *Relogio) Desvio() (time.Duration, time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.medido, r.medidoEm
}

func (r *Relogio) observar(data string, ida, volta time.Time) {
	t, err := http.ParseTime(data)
	if err != nil {
		return
	}
	meio := ida.Add(volta.Sub(ida) / 2)
	d := t.Sub(meio).Round(time.Second)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.medido, r.medidoEm = d, time.Now()
	if d > desvioMinimo || d < -desvioMinimo {
		r.desvio = d
	} else {
		r.desvio = 0
	}
}

type transporte struct {
	base    http.RoundTripper
	relogio *Relogio
	agente  string
}

func (t *transporte) RoundTrip(req *http.Request) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("User-Agent", t.agente)
	ida := time.Now()
	resp, err := t.base.RoundTrip(r)
	if err == nil && t.relogio != nil && HostPermitido(req.URL.Hostname()) {
		t.relogio.observar(resp.Header.Get("Date"), ida, time.Now())
	}
	return resp, err
}

// NovoCliente cria o cliente HTTP usado com a EBC: com tempos limite,
// proxy opcional, só aceita redirecionamentos para a EBC e alimenta o relógio.
func NovoCliente(rel *Relogio, proxy, versao string) (*http.Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 60 * time.Second
	tr.TLSHandshakeTimeout = 20 * time.Second
	if proxy != "" {
		pu, err := url.Parse(proxy)
		if err != nil || pu.Host == "" {
			return nil, fmt.Errorf("proxy inválido: %q", proxy)
		}
		tr.Proxy = http.ProxyURL(pu)
	}
	return &http.Client{
		Transport: &transporte{base: tr, relogio: rel, agente: "vb-downloader/" + versao},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("redirecionamentos demais")
			}
			if !HostPermitido(req.URL.Hostname()) {
				return fmt.Errorf("redirecionado para fora da EBC: %s", req.URL.Host)
			}
			return nil
		},
	}, nil
}
