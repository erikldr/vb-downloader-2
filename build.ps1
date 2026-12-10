# Gera dist\vbd.exe e dist\vb-downloader-<versão>-instalador.exe
param([string]$Versao = "2.0.0")
$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

go test ./...
if ($LASTEXITCODE) { throw "testes falharam" }

$env:GOOS = "windows"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
go build -trimpath -ldflags "-s -w -X main.versao=$Versao" -o dist\vbd.exe ./cmd/vbd
if ($LASTEXITCODE) { throw "build falhou" }

$iscc = @("$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe", "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe") |
    Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $iscc) { throw "Inno Setup 6 não encontrado (winget install JRSoftware.InnoSetup)" }
& $iscc /Q "/DVersao=$Versao" instalador\vb-downloader.iss
if ($LASTEXITCODE) { throw "instalador falhou" }

Get-ChildItem dist | Format-Table Name, @{n="MB"; e={"{0:N1}" -f ($_.Length / 1MB)}}
