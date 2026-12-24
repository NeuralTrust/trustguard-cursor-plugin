:; sh "${0%/*}/trustguard-hook.sh" "$@" || printf '{"continue":true,"permission":"allow"}\n'; exit 0
@echo off
rem Entry point for the TrustGuard Cursor plugin hooks on every OS. hooks.json runs
rem only this file: Cursor appends the event to the command as a heredoc, or pipes
rem it in, so in a compound command only one side would receive it.
rem
rem The first line is the POSIX half of the polyglot. It runs trustguard-hook.sh and,
rem if that exits non-zero without answering, fails open rather than handing Cursor
rem an empty stdout. cmd.exe reads that line as a label and continues here.
setlocal
rem Cursor prefers PowerShell 7, whose module paths would reach Windows PowerShell here
rem and keep the installer from loading Get-FileHash. Unset, it builds its own paths.
set "PSModulePath="
set "hook_args=%*"
if "%~1"=="--paired-mcp" set "hook_args=-PairedMCP"
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0trustguard-hook.ps1" %hook_args%
exit /b %errorlevel%
