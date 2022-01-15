@ECHO OFF
REM =============================================================================
REM  SENTINEL .env Initializer (cmd.exe wrapper)
REM  Usage:
REM    init-env           creates .env if missing, validates if present
REM    init-env /force    DELETE existing .env and regenerate all secrets
REM =============================================================================

SETLOCAL ENABLEDELAYEDEXPANSION

SET "SCRIPT_DIR=%~dp0"
IF "%SCRIPT_DIR:~-1%"=="\" SET "SCRIPT_DIR=%SCRIPT_DIR:~0,-1%"
SET "REPO_ROOT=%SCRIPT_DIR%"
IF NOT EXIST "%REPO_ROOT%\scripts\init-env.ps1" (
    FOR %%I IN ("%SCRIPT_DIR%\..") DO SET "REPO_ROOT=%%~fI"
)

SET "PS_ARGS=-NoProfile -ExecutionPolicy Bypass -File "%REPO_ROOT%\scripts\init-env.ps1""

:PARSE
IF "%~1"=="" GOTO DONE
IF /I "%~1"=="/force" SET "PS_ARGS=%PS_ARGS% -Force"
SHIFT
GOTO PARSE
:DONE

ECHO.
ECHO  ======= SENTINEL .env INITIALIZER =======
ECHO  Repo: %REPO_ROOT%
ECHO  Args: %PS_ARGS%
ECHO  =========================================
ECHO.

powershell.exe %PS_ARGS%
SET "EXITCODE=%ERRORLEVEL%"

IF %EXITCODE% NEQ 0 (
    ECHO.
    ECHO [init-env] Failed with code %EXITCODE%.
)
ENDLOCAL & EXIT /B %EXITCODE%
