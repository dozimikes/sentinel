@ECHO OFF
REM =============================================================================
REM  SENTINEL Dev Stack — single-command launcher (cmd.exe wrapper)
REM  Usage:
REM    start-dev               start all app services (Go + Rust + Python + Web)
REM    start-dev /infra        also boot docker compose infra+observability
REM    start-dev /only go,py   only specific groups (go,rust,python,web,cctv)
REM    start-dev /except cctv  skip listed groups
REM    start-dev /dry          print plan, don't launch
REM    start-dev /nowait       with /infra: skip docker health-check wait
REM    start-dev /launchdocker auto-start Docker Desktop if daemon unreachable
REM    start-dev /nolaunchdocker  disable Docker Desktop auto-start (default)
REM =============================================================================

SETLOCAL ENABLEDELAYEDEXPANSION

REM Locate repo root (this .cmd lives in repo root; strip trailing backslash)
SET "SCRIPT_DIR=%~dp0"
IF "%SCRIPT_DIR:~-1%"=="\" SET "SCRIPT_DIR=%SCRIPT_DIR:~0,-1%"
SET "REPO_ROOT=%SCRIPT_DIR%"

REM Sanity-check: fall back to one-level-up if .cmd ever moves into scripts\
IF NOT EXIST "%REPO_ROOT%\scripts\dev-start.ps1" (
    FOR %%I IN ("%SCRIPT_DIR%\..") DO SET "REPO_ROOT=%%~fI"
)

REM Build PowerShell args
SET "PS_ARGS=-NoProfile -ExecutionPolicy Bypass -File "%REPO_ROOT%\scripts\dev-start.ps1""

REM  STATE for arg gatherer: "" (idle), "Only", or "Except"
SET "GATHER_MODE="
SET "GATHER_BUF="

:PARSE
IF "%~1"=="" GOTO GATHER_FLUSH

REM  If we're mid-gather (Only / Except), check whether this token is a new
REM  flag (starts with "/").  If yes -> flush the gather first, then fall
REM  through to single-flag handling below.  Otherwise -> append to buffer.
IF NOT "!GATHER_MODE!"=="" (
    SET "T=%~1"
    IF "!T:~0,1!"=="/" ( GOTO GATHER_FLUSH_AND_HANDLE )
    IF "!GATHER_BUF!"=="" ( SET "GATHER_BUF=%~1" ) ELSE ( SET "GATHER_BUF=!GATHER_BUF!,%~1" )
    SHIFT
    GOTO PARSE
)

IF /I "%~1"=="/infra"            ( SET "PS_ARGS=%PS_ARGS% -Infra"          & SHIFT & GOTO PARSE )
IF /I "%~1"=="/nowait"           ( SET "PS_ARGS=%PS_ARGS% -NoInfraWait"    & SHIFT & GOTO PARSE )
IF /I "%~1"=="/dry"              ( SET "PS_ARGS=%PS_ARGS% -DryRun"         & SHIFT & GOTO PARSE )
IF /I "%~1"=="/launchdocker"     ( SET "PS_ARGS=%PS_ARGS% -LaunchDocker"   & SHIFT & GOTO PARSE )
IF /I "%~1"=="/nolaunchdocker"   ( SET "PS_ARGS=%PS_ARGS% -NoLaunchDocker" & SHIFT & GOTO PARSE )
IF /I "%~1"=="/only"             ( SET "GATHER_MODE=Only"   & SET "GATHER_BUF=" & SHIFT & GOTO PARSE )
IF /I "%~1"=="/except"           ( SET "GATHER_MODE=Except" & SET "GATHER_BUF=" & SHIFT & GOTO PARSE )

REM Unknown token — ignore and continue
SHIFT
GOTO PARSE

:GATHER_FLUSH_AND_HANDLE
REM  Flush current gather buffer, then fall through to :PARSE so the current
REM  token %1 (which starts with "/") gets re-processed by the single-flags
REM  IF-chain above in a fresh loop iteration.
IF NOT "!GATHER_BUF!"=="" SET "PS_ARGS=!PS_ARGS! -!GATHER_MODE! !GATHER_BUF!"
SET "GATHER_MODE="
SET "GATHER_BUF="
GOTO PARSE

:GATHER_FLUSH
REM  End of argument list.  Flush any remaining gather buffer.
IF NOT "!GATHER_MODE!"=="" (
    IF NOT "!GATHER_BUF!"=="" SET "PS_ARGS=!PS_ARGS! -!GATHER_MODE! !GATHER_BUF!"
    SET "GATHER_MODE="
    SET "GATHER_BUF="
)

:DONE

REM Show banner
ECHO.
ECHO  ======= SENTINEL DEV STACK LAUNCHER =======
ECHO  Repo: %REPO_ROOT%
ECHO  Args: %PS_ARGS%
ECHO  ===========================================
ECHO.

REM PowerShell 5 on Windows may block .ps1 by default; Bypass covers that.
powershell.exe %PS_ARGS%
SET "EXITCODE=%ERRORLEVEL%"

IF %EXITCODE% NEQ 0 (
    ECHO.
    ECHO [start-dev] Stack exited with code %EXITCODE%.
)
ENDLOCAL & EXIT /B %EXITCODE%
