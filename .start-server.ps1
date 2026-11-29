$ErrorActionPreference = "Stop"
Set-Location "C:\Source\windshift\core"
$env:SSO_SECRET = (Get-Content ".demo-session-secret" -Raw).Trim()
if (-not (Test-Path "data")) { New-Item -ItemType Directory "data" | Out-Null }
Start-Process -FilePath ".\windshift.exe" `
  -ArgumentList '-db','windshift-local.db','-attachment-path','data','-p','8080','-no-csrf','--allowed-hosts','localhost,127.0.0.1','--mcp' `
  -WorkingDirectory "C:\Source\windshift\core" `
  -RedirectStandardOutput "windshift-run.log" -RedirectStandardError "windshift-err.log" `
  -WindowStyle Hidden
Write-Host "windshift.exe launched (fresh db: windshift-local.db)"
