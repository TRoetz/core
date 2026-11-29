$ErrorActionPreference = "Stop"
Set-Location "C:\Source\windshift\core"
$secret = (Get-Content ".demo-session-secret" -Raw).Trim()
$env:SSO_SECRET = $secret
& cmd /c ""C:\Source\windshift\core\windshift.exe" -db demo.db -p 8080 -no-csrf --allowed-hosts localhost,127.0.0.1 --mcp >> demo-server.log 2>&1"
