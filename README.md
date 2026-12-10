# VB Downloader 2

Baixa automaticamente **"A Voz do Brasil"** todo dia útil e deixa o MP3 na pasta
que a automação da rádio usa. Roda como **serviço do Windows**: sobe com o PC,
funciona sem ninguém logado e não precisa de terminal nem de Python.

## Instalação

1. Execute `vb-downloader-2.0.0-instalador.exe` (pede permissão de administrador).
2. No fim, a tela de configuração abre no navegador. Informe:
   - **Pasta de destino**: onde a automação busca o arquivo;
   - **Nome do arquivo**: o mesmo nome todos os dias (ex.: `voz_do_brasil`);
   - opcionalmente, o **endereço de monitoramento** (veja abaixo).
3. Pronto. O atalho **VB Downloader** (menu Iniciar/área de trabalho) abre
   `http://localhost:8765` a qualquer momento, com a situação do dia,
   o botão **Baixar agora**, o **Diagnóstico** e o **Registro**.

Se a versão 1 (Python) estava instalada, a pasta e o nome configurados nela são
importados na primeira instalação. Depois, remova a versão antiga para as duas
não gravarem o mesmo arquivo: `pip uninstall vb-downloader` e apague o atalho
dela da inicialização do Windows.

## Como funciona

- A cada 30 s o serviço verifica: *é dia de edição, está dentro do horário
  (padrão 20:00–23:00) e o arquivo de hoje ainda não foi baixado?* Se sim, tenta
  (padrão: a cada 2 min). O estado fica em disco, então reinício, queda de
  energia ou suspensão não atrapalham. Se o PC só for ligado depois do horário
  limite, ainda faz uma tentativa.
- **Descoberta**: lê a página do programa na EBC e pega o link `.mp3` cuja data
  no nome é a de hoje (aceita `9-12-26`, `09-12-26`, `09-12-2026`…). Se a página
  falhar, tenta os modelos de URL conhecidos.
- **Validação**: só aceita resposta que seja MP3 de verdade, completa e com
  tamanho mínimo. Baixa como `.part` e troca o arquivo de uma vez: a automação
  nunca pega um arquivo pela metade. Se o arquivo antigo estiver em uso, guarda o
  novo e tenta substituir de novo, sem baixar outra vez.
- **Hora certa**: usa sempre o horário de Brasília e corrige sozinho o relógio
  do PC usando a hora dos servidores da EBC.
- **Só fala com a EBC**: downloads e redirecionamentos fora de `ebc.com.br`
  são recusados.

## Regras atualizáveis (sem reinstalar)

O jeito de achar o arquivo fica em [`regras.json`](regras.json). Todas as
instalações baixam esse arquivo do GitHub a cada 6 h. **Se a EBC mudar o formato
de novo, basta corrigir `regras.json` no repositório e subir o número de
`versao`**: todas as rádios se ajustam sozinhas. Regras inválidas, ou com versão
menor que a embutida no programa, são ignoradas. Nesse caso o programa segue
com a última boa (cache) ou com a embutida.

`sem_edicao` aceita datas (`"2026-12-25"`) em que não há programa, para não
gerar alerta de falha.

> O endereço padrão é
> `https://raw.githubusercontent.com/erikldr/vb-downloader-2/main/regras.json`,
> então o repositório precisa ser público no GitHub, com esse nome.

## Alertas: saber quando falhou em outra rádio (gratuito)

Use o [healthchecks.io](https://healthchecks.io), que tem plano gratuito com 20 verificações:

1. Crie uma conta e um *check* para cada rádio.
2. Em **Schedule**, escolha *Cron*, use `0 21 * * 1-5`, fuso
   `America/Sao_Paulo` e tolerância (*grace*) de 2 a 3 horas. Ajuste ao seu horário limite.
3. Em **Integrations**, ligue e-mail e/ou Telegram (ambos gratuitos).
4. Copie o *ping URL* (`https://hc-ping.com/...`) para o campo **Endereço de
   monitoramento** na configuração da rádio.

O programa avisa quando baixa, quando desiste (com o motivo) e quando o serviço
inicia (com o diagnóstico). Se o PC estiver desligado ou sem internet, nenhum
aviso chega, e então **o próprio healthchecks alerta você**.

## Problemas comuns

| Sintoma | Causa e solução |
|---|---|
| Diagnóstico: "a unidade Z: parece ser mapeada" | Unidades mapeadas não existem para serviços. Use o caminho de rede completo: `\\servidor\pasta`. |
| Pasta de rede com "acesso negado" | O serviço roda como *Sistema Local*, que não acessa compartilhamentos. Em `services.msc` → *VB Downloader (A Voz do Brasil)* → Propriedades → **Logon**, use um usuário com acesso à pasta e reinicie o serviço. |
| "arquivo em uso" | A automação estava com o arquivo aberto. O novo já está baixado e a substituição é tentada de novo a cada intervalo. |
| Rede com proxy | Preencha **Proxy** em Configuração → Avançado. |
| Windows bloqueou o instalador (Smart App Control / SmartScreen) | O programa não é assinado digitalmente (assinatura é paga). No SmartScreen: *Mais informações → Executar assim mesmo*. Com o Smart App Control ativo, ele precisa ser desligado em Segurança do Windows → Controle de aplicativos. |

Arquivos do serviço: `C:\ProgramData\VBDownloader\` (`config.json`,
`estado.json`, `logs\vbd.log`).

## Linha de comando (opcional)

```
vbd baixar [-data AAAA-MM-DD] [-pasta CAMINHO] [-nome NOME]   baixa uma edição e sai
vbd diagnostico                                              verifica tudo
vbd executar                                                 roda na janela, sem serviço
vbd instalar | desinstalar | iniciar | parar                 controla o serviço (admin)
```

## Desenvolvimento

Requer [Go](https://go.dev) e, para o instalador, [Inno Setup 6](https://jrsoftware.org/isinfo.php)
(ambos gratuitos: `winget install GoLang.Go JRSoftware.InnoSetup`).

```
go test ./...
.\build.ps1 -Versao 2.0.0     # gera dist\vbd.exe e dist\vb-downloader-2.0.0-instalador.exe
```

Estrutura: `internal/ebc` (descoberta, download, relógio), `internal/app`
(configuração, agendamento, alertas, diagnóstico), `internal/web` (tela local),
`cmd/vbd` (linha de comando e serviço), `instalador/` (Inno Setup).
