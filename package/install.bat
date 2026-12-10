@echo off
rem =================================================================================================
rem  ViceNet 2.0.16 - installer for larp (CNF) with VISE
rem
rem  Copies into larp's bin\plugins folder (VISE loads every plugins\*.asi):
rem    bin\plugins\ViceNet.asi          the in-game part (a VISE plugin)
rem    bin\plugins\ViceNet\ViceNet.exe  the companion: AI, voices, dashboard, the in-game overlay
rem    bin\plugins\ViceNet\gamedata     streets, vehicles, shops and places read from the game
rem  Needs VISE installed first (run Install-VISE.cmd from the VISE Runner bundle).
rem  Brings your settings, keys, saves, voices and prompts over from the old mods\ViceNet folder.
rem  No admin rights. Internet only if you say yes to the local Whisper download at the end.
rem
rem  Options:  install.bat "D:\Games\larp"   use this larp folder
rem            /nopause                      don't wait for a key at the end
rem =================================================================================================
setlocal EnableExtensions DisableDelayedExpansion
title ViceNet installer
set "SRC=%~dp0"
set "SRC=%SRC:~0,-1%"
set "WANT="
set "NOPAUSE="
set "RC=0"
set "LARP="

:args
if "%~1"=="" goto args_done
if /i "%~1"=="/nopause" set "NOPAUSE=1" & shift & goto args
set "WANT=%~1"
shift
goto args
:args_done

echo.
echo  ViceNet 2.0.16 installer (larp + VISE)
echo  ==============================
echo.

if not exist "%SRC%\bin\plugins\ViceNet.asi" goto no_files
if not exist "%SRC%\bin\plugins\ViceNet\ViceNet.exe" goto no_files

if defined WANT (
    call :is_larp "%WANT%" && goto found
    echo  "%WANT%" isn't larp's folder: there's no bin\larp.exe in it.
    set "RC=1" & goto end
)

rem Extracted into larp's folder (or a folder inside it)?
call :is_larp "%SRC%" && goto found
call :is_larp "%SRC%\.." && goto found


rem larp running right now?
for /f "delims=" %%P in ('powershell -NoProfile -NonInteractive -Command "(Get-Process -Name 'larp*' -ErrorAction SilentlyContinue | Select-Object -First 1).Path" 2^>nul') do call :is_larp "%%~dpP." && goto found

rem Common places, 3 folder levels deep.
echo  Looking for larp's folder...
for %%R in ("%USERPROFILE%\Desktop" "%USERPROFILE%\Downloads" "%USERPROFILE%\Documents" "%USERPROFILE%\Games" "%SystemDrive%\Games") do if exist "%%~R\" if not defined LARP call :scan "%%~R" 3
if defined LARP goto found

:ask
echo.
echo  Couldn't find larp's folder by itself.
echo  Drag larp's folder onto this window (or paste its path), then press Enter.
echo  It's the folder with series-x.cmd (play.cmd in GIMZZY's build) and a "bin" folder.
echo  Leave it empty and press Enter to quit.
set "P="
set /p "P= larp folder: "
if not defined P goto cancelled
set "P=%P:"=%"
if not defined P goto cancelled
call :is_larp "%P%" && goto found
echo  There's no bin\larp.exe in "%P%".
goto ask

:found
echo  larp folder:
echo    "%LARP%"
choice /c YNQ /n /m " Install there? Y = yes, N = another folder, Q = quit: "
if errorlevel 3 goto cancelled
if errorlevel 2 goto ask

set "T=%LARP%\bin\plugins"
set "OLD=%LARP%\mods"
if not exist "%LARP%\bin\vise_core.dll" goto no_vise

:wait_game
tasklist /nh /fi "imagename eq larp.exe" 2>nul | find /i "larp.exe" >nul || goto wait_companion
echo.
echo  larp.exe is running. Close the game, then press a key here (or close this window to stop).
pause >nul
goto wait_game

:wait_companion
rem ViceNet.exe quits by itself when the game closes; give it a moment, then offer to stop it.
tasklist /nh /fi "imagename eq ViceNet.exe" 2>nul | find /i "ViceNet.exe" >nul || goto copy
timeout /t 3 /nobreak >nul
tasklist /nh /fi "imagename eq ViceNet.exe" 2>nul | find /i "ViceNet.exe" >nul || goto copy
echo.
echo  ViceNet.exe (the companion) is still running, so it can't be replaced.
choice /c YN /n /m " Stop it now? (Y/N) "
if errorlevel 2 goto cancelled
taskkill /im ViceNet.exe /f >nul 2>&1
timeout /t 1 /nobreak >nul

:copy
set "BK=%LARP%\ViceNet-backup"
if not exist "%T%\ViceNet\" mkdir "%T%\ViceNet" 2>nul
rem Bring the old install's settings and data over once (config.json, keys, saves, voices, prompts...).
if exist "%T%\ViceNet\config.json" goto copy_new
if not exist "%OLD%\ViceNet\config.json" goto copy_new
echo  Bringing your settings, saves and voices over from mods\ViceNet...
xcopy /e /i /q /y "%OLD%\ViceNet" "%T%\ViceNet" >nul 2>&1 || goto copy_failed
:copy_new
rem The old ViceHook-era plugin: out of mods, so nothing loads two ViceNets.
if exist "%OLD%\ViceNet.asi" (
    if not exist "%BK%\" mkdir "%BK%" 2>nul
    move /y "%OLD%\ViceNet.asi" "%BK%\ViceNet.asi.vicehook" >nul 2>&1 && echo  Moved the old mods\ViceNet.asi to "%BK%"
)
if exist "%OLD%\HelloMenu.asi" (
    if not exist "%BK%\" mkdir "%BK%" 2>nul
    move /y "%OLD%\HelloMenu.asi" "%BK%\HelloMenu.asi" >nul 2>&1
)
if exist "%T%\ViceNet.asi" (
    if not exist "%BK%\" mkdir "%BK%" 2>nul
    copy /y "%T%\ViceNet.asi" "%BK%\ViceNet.asi.old" >nul 2>&1
)
copy /y "%SRC%\bin\plugins\ViceNet.asi" "%T%\ViceNet.asi" >nul 2>&1 || goto copy_failed
xcopy /e /i /q /y "%SRC%\bin\plugins\ViceNet" "%T%\ViceNet" >nul 2>&1 || goto copy_failed
fc /b "%SRC%\bin\plugins\ViceNet.asi" "%T%\ViceNet.asi" >nul 2>&1 || goto copy_failed
fc /b "%SRC%\bin\plugins\ViceNet\ViceNet.exe" "%T%\ViceNet\ViceNet.exe" >nul 2>&1 || goto copy_failed
echo.
echo  Done: ViceNet is installed in
echo    "%T%"
echo.
if not exist "%T%\ViceNet\whisper\models\*.bin" goto whisper_ask
dir /s /b "%T%\ViceNet\whisper\bin\whisper-server.exe" >nul 2>&1 && goto whisper_done
:whisper_ask
echo  Local speech-to-text: ViceNet can download whisper.cpp + the base.en model (about 150 MB)
echo  into plugins\ViceNet\whisper so push-to-talk works offline and free. (Also one click on the
echo  dashboard's Whisper page later.)
choice /c YN /n /m " Install the local Whisper now? (Y/N) "
if errorlevel 2 goto whisper_done
powershell -NoProfile -ExecutionPolicy Bypass -File "%SRC%\install-whisper.ps1" -ViceNetDir "%T%\ViceNet" || (echo  Whisper download failed. Try the dashboard's Whisper page, or by hand: get whisper-bin-x64.zip from
echo  github.com/ggml-org/whisper.cpp/releases/tag/v1.8.2 and unzip it into bin\plugins\ViceNet\whisper\bin)
:whisper_done
echo.
echo  Start the game as usual (borderless or windowed, so ViceNet's overlay shows over it).
echo  Then open http://localhost:8080 in your browser and add your OpenRouter key
echo  (Dashboard ^> API Keys). F3 in game shows the dashboard address and the keys.
echo  To uninstall: delete bin\plugins\ViceNet.asi and the bin\plugins\ViceNet folder.
goto end

:no_files
echo  bin\plugins\ViceNet.asi or bin\plugins\ViceNet\ViceNet.exe isn't next to install.bat.
echo  Extract the whole zip first (right-click it, Extract All...), then run install.bat from there.
set "RC=1"
goto end

:no_vise
echo.
echo  VISE isn't installed in this larp folder (no bin\vise_core.dll).
echo  ViceNet 1.15 is a VISE plugin. Run Install-VISE.cmd from the VISE Runner bundle first
echo  (github.com/letilav0/VISE releases), then run this again.
echo  Note: VISE replaces bin\xinput1_4.dll, so ViceHook-based mods stop loading (it keeps a backup).
echo  ViceNet needs nothing else: not ViceHook, not Kerosene.
set "RC=1"
goto end

:copy_failed
echo  Copying failed: is the game or ViceNet.exe still running, or the disk full? Close them and try again.
set "RC=1"
goto end

:cancelled
echo.
echo  Cancelled. Nothing was changed.
goto end

:end
if not defined NOPAUSE echo.
if not defined NOPAUSE pause
endlocal & exit /b %RC%


rem ---- Is %1 larp's folder (or its bin folder)? Sets LARP. ----------------------------------------
:is_larp
if "%~1"=="" exit /b 1
set "P2=%~f1"
if "%P2:~-1%"=="\" set "P2=%P2:~0,-1%"
if exist "%P2%\bin\larp*.exe" goto is_larp_yes
if not exist "%P2%\larp*.exe" exit /b 1
for %%I in ("%P2%") do if /i not "%%~nxI"=="bin" exit /b 1
for %%I in ("%P2%\..") do set "P2=%%~fI"
if "%P2:~-1%"=="\" set "P2=%P2:~0,-1%"
:is_larp_yes
set "LARP=%P2%"
exit /b 0

rem ---- Search %1 for bin\larp*.exe, %2 levels deep (first match wins) ------------------------------
:scan
if defined LARP exit /b 0
if exist "%~1\bin\larp*.exe" (call :is_larp "%~1" & exit /b 0)
if "%~2"=="0" exit /b 0
set /a SD=%~2-1
for /d %%S in ("%~1\*") do if not defined LARP call :scan_dir "%%~fS" %SD%
exit /b 0
:scan_dir
for %%X in (AppData node_modules Kerosene-backup ViceNet-backup "$Recycle.Bin") do if /i "%~nx1"=="%%~X" exit /b 0
call :scan "%~1" %~2
exit /b 0
