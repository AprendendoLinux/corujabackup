# Gera o agente para Windows e o instalador (dist\coruja-agent-setup.exe). Uso: .\packaging\windows\build.ps1 -Version 0.0.100
param([string]$Version = "0.0.0")
$ErrorActionPreference = "Stop"
$root = Resolve-Path "$PSScriptRoot\..\.."
Set-Location $root
New-Item -ItemType Directory -Force dist\windows | Out-Null
$env:CGO_ENABLED = "0"; $env:GOOS = "windows"; $env:GOARCH = "amd64"
# ícone e descrição dos executáveis (Programas e Recursos, Explorer, Gerenciador de Tarefas): os .syso do
# repositório já trazem o ícone; aqui eles ganham também a versão, que o Windows só mostra com o bloco de versão.
$num = ($Version -replace '[^0-9.].*$', '')
if ($num -match '^\d+(\.\d+){1,3}$') {
  $winres = @("--icon", "$root\packaging\windows\coruja.ico", "--arch", "amd64", "--product-name", "Coruja Backup", "--product-version", $num, "--file-version", $num, "--copyright", "Henrique Fagundes - Licença MIT")
  Push-Location cmd\agent
  go run github.com/tc-hib/go-winres@v0.3.3 simply @winres --manifest none --file-description "Coruja Backup - Agente" --original-filename coruja-agent.exe
  $rc = $LASTEXITCODE; Pop-Location
  if ($rc -ne 0) { throw "go-winres do agente falhou" }
  Push-Location cmd\coruja-bandeja
  go run github.com/tc-hib/go-winres@v0.3.3 simply @winres --manifest gui --file-description "Coruja Backup - Ícone na bandeja" --original-filename coruja-bandeja.exe
  $rc = $LASTEXITCODE; Pop-Location
  if ($rc -ne 0) { throw "go-winres da bandeja falhou" }
}
go build -trimpath -ldflags "-s -w -X github.com/AprendendoLinux/corujabackup/internal/version.Version=$Version" -o dist\windows\coruja-agent.exe .\cmd\agent
if ($LASTEXITCODE -ne 0) { throw "go build falhou" }
go build -trimpath -ldflags "-s -w -H windowsgui" -o dist\windows\coruja-bandeja.exe .\cmd\coruja-bandeja
if ($LASTEXITCODE -ne 0) { throw "go build da bandeja falhou" }
$iscc = @("${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "$env:ProgramFiles\Inno Setup 6\ISCC.exe") | Where-Object { Test-Path $_ } | Select-Object -First 1
if (-not $iscc) {
  choco install innosetup -y --no-progress | Out-Null
  $iscc = @("${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe", "$env:ProgramFiles\Inno Setup 6\ISCC.exe") | Where-Object { Test-Path $_ } | Select-Object -First 1
}
if (-not $iscc) { throw "Inno Setup 6 não encontrado" }
& $iscc /Qp "/DAppVersion=$Version" "/DAgentExe=$root\dist\windows\coruja-agent.exe" "/DTrayExe=$root\dist\windows\coruja-bandeja.exe" packaging\windows\coruja-agent.iss
if ($LASTEXITCODE -ne 0) { throw "ISCC falhou" }
Get-Item dist\coruja-agent-setup.exe | Format-List Name, Length
