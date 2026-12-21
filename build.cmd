@echo off
setlocal
cd /d "%~dp0"
set "GOOS=windows"
set "GOARCH=amd64"
set "CGO_ENABLED=0"
if not exist build mkdir build
go mod verify || exit /b 1
go test -buildvcs=false ./... || exit /b 1
go build -buildvcs=false -trimpath -tags desktop,production -ldflags="-s -w -H windowsgui" -o build\MOEX_Risks.exe . || exit /b 1
echo Built build\MOEX_Risks.exe
