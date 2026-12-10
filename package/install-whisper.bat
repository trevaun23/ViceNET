@echo off
rem ViceNet - install the local Whisper speech-to-text server (whisper.cpp) into larp\bin\plugins\ViceNet\whisper\
rem Usage: install-whisper.bat "D:\Games\larp"    (or run install.bat, which offers it)
rem Same as the "Install local Whisper" button on the dashboard's Whisper page.
setlocal
set "LARP=%~1"
if not defined LARP set /p "LARP= larp folder (drag it here): "
set "LARP=%LARP:"=%"
if not exist "%LARP%\bin\plugins\ViceNet\" (echo  No bin\plugins\ViceNet in "%LARP%": install ViceNet first. & pause & exit /b 1)
powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0install-whisper.ps1" -ViceNetDir "%LARP%\bin\plugins\ViceNet" %2 %3 %4
if errorlevel 1 (echo  Whisper install failed; try the dashboard's Whisper page. & pause & exit /b 1)
if not "%~2"=="/nopause" pause
