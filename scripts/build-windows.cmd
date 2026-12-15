@echo off
setlocal
cd /d "%~dp0.."

where go >nul 2>nul
if errorlevel 1 (
  echo go was not found in PATH. Install Go 1.27.0 or later.
  exit /b 1
)

set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64
if not exist dist mkdir dist

go build -trimpath -ldflags "-s -w" -o dist\mote-windows-amd64.exe .\cmd\mote
if errorlevel 1 exit /b 1

echo Built dist\mote-windows-amd64.exe
