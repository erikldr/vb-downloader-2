//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/erikldr/vb-downloader-2/internal/app"
)

const (
	nomeServico = "VBDownloader"
	nomeExibido = "VB Downloader (A Voz do Brasil)"
	descricao   = "Baixa automaticamente o programa A Voz do Brasil. Situação e configuração em http://localhost:8765"
)

func eServico() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

type servico struct{}

func (servico) Execute(_ []string, pedidos <-chan svc.ChangeRequest, st chan<- svc.Status) (bool, uint32) {
	st <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fim := make(chan error, 1)
	go func() { fim <- rodar(ctx, false) }()
	st <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}

	for {
		select {
		case p := <-pedidos:
			switch p.Cmd {
			case svc.Interrogate:
				st <- p.CurrentStatus
			case svc.Stop, svc.Shutdown:
				st <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case <-fim:
				case <-time.After(20 * time.Second):
				}
				return false, 0
			}
		case err := <-fim:
			if err != nil {
				// Sai com erro para o Windows aplicar a recuperação (reiniciar).
				return true, 1
			}
			return false, 0
		}
	}
}

func rodarServico() {
	_ = svc.Run(nomeServico, servico{})
}

func conectar() (*mgr.Mgr, error) {
	m, err := mgr.Connect()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errors.New("execute como administrador")
	}
	return m, err
}

func instalar() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.Abs(exe)
	m, err := conectar()
	if err != nil {
		return err
	}
	defer m.Disconnect()

	cfg := mgr.Config{
		DisplayName:      nomeExibido,
		Description:      descricao,
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true, // espera a rede subir
	}
	s, err := m.OpenService(nomeServico)
	if err == nil { // já existe: atualiza (reinstalação/atualização)
		atual, err := s.Config()
		if err == nil {
			atual.BinaryPathName = `"` + exe + `"`
			atual.DisplayName, atual.Description = cfg.DisplayName, cfg.Description
			atual.StartType, atual.DelayedAutoStart = cfg.StartType, cfg.DelayedAutoStart
			err = s.UpdateConfig(atual) // preserva a conta de logon escolhida
		}
		if err != nil {
			s.Close()
			return fmt.Errorf("não consegui atualizar o serviço: %w", err)
		}
		fmt.Println("Serviço atualizado.")
	} else {
		s, err = m.CreateService(nomeServico, exe, cfg)
		if err != nil {
			return fmt.Errorf("não consegui criar o serviço: %w", err)
		}
		fmt.Println("Serviço instalado.")
	}
	defer s.Close()

	// Se cair, o Windows reinicia: 10 s, 30 s, depois a cada 2 min.
	acoes := []mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 2 * time.Minute},
	}
	if err := s.SetRecoveryActions(acoes, 24*60*60); err != nil {
		fmt.Println("Aviso: não consegui configurar a recuperação automática:", err)
	}
	_ = s.SetRecoveryActionsOnNonCrashFailures(true)

	prepararConfig()
	return nil
}

// prepararConfig cria a configuração na primeira instalação, aproveitando
// a da versão antiga (Python) se existir.
func prepararConfig() {
	caminho := filepath.Join(app.PastaDados(), "config.json")
	if _, err := os.Stat(caminho); err == nil {
		return
	}
	c, antiga := app.ImportarConfigAntiga()
	if !antiga {
		c = app.ConfigPadrao()
	}
	if err := app.SalvarConfig(caminho, c); err != nil {
		fmt.Println("Aviso: não consegui criar a configuração:", err)
		return
	}
	if antiga {
		fmt.Printf("Configuração da versão anterior importada: %s\n", c.ArquivoFinal())
	}
}

func desinstalar() error {
	m, err := conectar()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomeServico)
	if err != nil {
		fmt.Println("O serviço não está instalado.")
		return nil
	}
	defer s.Close()
	_ = pararServico(s)
	if err := s.Delete(); err != nil {
		return err
	}
	fmt.Println("Serviço removido. Configuração e registros continuam em", app.PastaDados())
	return nil
}

func iniciar() error {
	m, err := conectar()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomeServico)
	if err != nil {
		return errors.New("serviço não instalado (use: vbd instalar)")
	}
	defer s.Close()
	if st, err := s.Query(); err == nil && st.State == svc.Running {
		fmt.Println("O serviço já está rodando.")
		return nil
	}
	if err := s.Start(); err != nil {
		return err
	}
	fmt.Println("Serviço iniciado. Acompanhe em http://localhost:8765")
	return nil
}

func parar() error {
	m, err := conectar()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(nomeServico)
	if err != nil {
		return errors.New("serviço não instalado")
	}
	defer s.Close()
	if err := pararServico(s); err != nil {
		return err
	}
	fmt.Println("Serviço parado.")
	return nil
}

func pararServico(s *mgr.Service) error {
	st, err := s.Query()
	if err != nil || st.State == svc.Stopped {
		return err
	}
	if _, err := s.Control(svc.Stop); err != nil {
		return err
	}
	for i := 0; i < 60; i++ {
		time.Sleep(500 * time.Millisecond)
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			return err
		}
	}
	return errors.New("o serviço não parou a tempo")
}
