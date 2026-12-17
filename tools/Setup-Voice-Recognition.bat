@echo off
setlocal EnableExtensions DisableDelayedExpansion
set "mode=%~1"
if not defined mode set "mode=--setup"
if not "%~2"=="" set "CADUCEUS_OMNIVOICE=%~f2"
if not defined CADUCEUS_OMNIVOICE if exist "%~dp0.venv-omni-gpu\Scripts\python.exe" set "CADUCEUS_OMNIVOICE=%~dp0."
if not defined CADUCEUS_OMNIVOICE if exist "C:\OmniVoice\.venv-omni-gpu\Scripts\python.exe" set "CADUCEUS_OMNIVOICE=C:\OmniVoice"
if not defined CADUCEUS_OMNIVOICE (
    echo Enter the trusted OmniVoice folder containing .venv-omni-gpu, omni-model and omni-voices.
    set /p "CADUCEUS_OMNIVOICE=Folder: "
)
if not defined CADUCEUS_OMNIVOICE goto missing
set "CADUCEUS_OMNIVOICE=%CADUCEUS_OMNIVOICE:"=%"
if not exist "%CADUCEUS_OMNIVOICE%\.venv-omni-gpu\Scripts\python.exe" goto missing
"%CADUCEUS_OMNIVOICE%\.venv-omni-gpu\Scripts\python.exe" -I "%~dp0voice_setup.py" "%mode%"
set "rc=%errorlevel%"
goto finish
:missing
echo OmniVoice Python was not found. See docs/DESKTOP.md - OmniVoice on Windows.
set "rc=1"
:finish
if "%~1"=="" pause
exit /b %rc%
