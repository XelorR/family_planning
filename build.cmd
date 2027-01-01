@echo off
rem Family Planner: build on Windows (on Linux and macOS use build.sh).
rem
rem   build.cmd                  core tests + Android + Windows x86-64
rem   build.cmd --only windows,android,linux,server
rem   build.cmd --arch x86-64,arm ^| all
rem   build.cmd --all            all platforms and architectures (whatever is impossible here is skipped)
rem   build.cmd --package zip,winget,scoop,aab    build.cmd --package-all
rem   build.cmd --play ^| --fdroid ^| --pin ^| --no-tests ^| --dry-run ^| --help
rem
rem The script only installs the pinned Go into .tools\ (verifying sha256) and starts the builder
rem tools\fpbuild, the same one build.sh uses. It needs curl.exe, tar.exe and certutil, which ship
rem with Windows 10 (1803+) and Windows 11. PowerShell is not used.
setlocal EnableExtensions EnableDelayedExpansion
chcp 65001 >nul

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"
set "TOOLS=%ROOT%\.tools"
set "LOCK=%ROOT%\tools.lock"

set "HOST_ARCH=amd64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "HOST_ARCH=arm64"
if /i "%PROCESSOR_ARCHITEW6432%"=="ARM64" set "HOST_ARCH=arm64"

set "PIN=0"
for %%x in (%*) do if /i "%%~x"=="--pin" set "PIN=1"

set "NAME=go-windows-%HOST_ARCH%"
set "VER=" & set "URL=" & set "SHA="
for /f "usebackq eol=# tokens=1-4 delims=|" %%a in ("%LOCK%") do (
  if "%%a"=="%NAME%" ( set "VER=%%b" & set "URL=%%c" & set "SHA=%%d" )
)
if not defined URL ( echo [x] tools.lock has no entry %NAME% & exit /b 2 )
for %%f in ("%URL%") do set "FILENAME=%%~nxf"
set "GOROOT_DIR=%TOOLS%\go-%VER%-windows-%HOST_ARCH%"

if exist "%GOROOT_DIR%\.fp-ok" if exist "%GOROOT_DIR%\bin\go.exe" goto :haveGo
if not exist "%TOOLS%\downloads" mkdir "%TOOLS%\downloads"
set "FILE=%TOOLS%\downloads\%FILENAME%"
if defined SHA if exist "%FILE%" (
  call :sha256 "%FILE%"
  if /i "!GOT!"=="%SHA%" goto :extract
)
if not defined SHA if "%PIN%"=="0" ( echo [x] No sha256 pinned for %NAME% in tools.lock. Run once: build.cmd --pin & exit /b 2 )
echo ==^> Downloading Go %VER%: %URL%
if exist "%FILE%.part" del /q "%FILE%.part"
curl.exe -fL --retry 3 --connect-timeout 30 -o "%FILE%.part" "%URL%" || ( echo [x] Could not download %URL% & exit /b 2 )
call :sha256 "%FILE%.part"
if defined SHA (
  if /i not "!GOT!"=="%SHA%" ( del /q "%FILE%.part" & echo [x] Go sha256 mismatch: expected %SHA%, got !GOT!. The file was deleted. & exit /b 2 )
) else (
  call :officialSha
  if not defined OFF ( del /q "%FILE%.part" & echo [x] Could not get the official Go sha256 from go.dev & exit /b 2 )
  if /i not "!OFF!"=="!GOT!" ( del /q "%FILE%.part" & echo [x] Go sha256 does not match the official one & exit /b 2 )
  call :lockSetSha "%NAME%" "!GOT!" || exit /b 2
  echo ==^> Pinned in tools.lock: %NAME% !GOT!
)
move /y "%FILE%.part" "%FILE%" >nul

:extract
if exist "%GOROOT_DIR%" rmdir /s /q "%GOROOT_DIR%"
if exist "%TOOLS%\go-extract" rmdir /s /q "%TOOLS%\go-extract"
mkdir "%TOOLS%\go-extract"
tar -xf "%FILE%" -C "%TOOLS%\go-extract" || ( echo [x] Could not unpack %FILE% & exit /b 2 )
move "%TOOLS%\go-extract\go" "%GOROOT_DIR%" >nul || exit /b 2
rmdir /s /q "%TOOLS%\go-extract"
type nul > "%GOROOT_DIR%\.fp-ok"

:haveGo
rem All Go state lives inside .tools; %%USERPROFILE%%\go is not touched.
set "PATH=%GOROOT_DIR%\bin;%TOOLS%\bin;%PATH%"
set "GOPATH=%TOOLS%\gopath"
set "GOMODCACHE=%TOOLS%\gopath\pkg\mod"
set "GOCACHE=%TOOLS%\gocache"
set "GOBIN=%TOOLS%\bin"
set "GOENV=%TOOLS%\go.env"
set "GOTOOLCHAIN=local"
set "GOFLAGS=-modcacherw"
go telemetry off >nul 2>&1
if not exist "%TOOLS%\bin" mkdir "%TOOLS%\bin"
pushd "%ROOT%\tools\fpbuild"
go build -o "%TOOLS%\bin\fpbuild.exe" . || ( popd & echo [x] Could not build tools\fpbuild & exit /b 2 )
popd
set "FP_ROOT=%ROOT%"
"%TOOLS%\bin\fpbuild.exe" %*
exit /b %ERRORLEVEL%

rem ---------------------------------------------------------------- subroutines

:sha256
rem certutil prints the hash on the second line; older Windows versions put spaces between bytes
set "GOT="
for /f "skip=1 delims=" %%h in ('certutil -hashfile "%~1" SHA256') do if not defined GOT set "GOT=%%h"
set "GOT=%GOT: =%"
exit /b 0

:officialSha
rem The line with the file name in the go.dev list, then the first "sha256" line after it.
set "OFF=" & set "FNLINE="
set "JSON=%TOOLS%\downloads\go-releases.json"
curl.exe -fsL --retry 3 -o "%JSON%" "https://go.dev/dl/?mode=json&include=all" || exit /b 0
for /f "tokens=1 delims=:" %%n in ('findstr /n /c:"%FILENAME%" "%JSON%"') do if not defined FNLINE set "FNLINE=%%n"
if not defined FNLINE exit /b 0
for /f "tokens=1,* delims=:" %%n in ('findstr /n /c:"sha256" "%JSON%"') do (
  if not defined OFF if %%n GTR !FNLINE! (
    set "V=%%o"
    set "V=!V:"sha256"=!"
    set "V=!V::=!" & set "V=!V:"=!" & set "V=!V:,=!" & set "V=!V: =!"
    set "OFF=!V!"
  )
)
exit /b 0

:lockSetSha
rem Rewrites the 4th field of line %~1 in tools.lock.
set "TMPL=%LOCK%.tmp"
if exist "%TMPL%" del /q "%TMPL%"
for /f "usebackq delims=" %%l in ("%LOCK%") do (
  set "L=%%l"
  for /f "tokens=1-3 delims=|" %%a in ("%%l") do if "%%a"=="%~1" set "L=%%a|%%b|%%c|%~2"
  >>"%TMPL%" echo(!L!
)
move /y "%TMPL%" "%LOCK%" >nul
exit /b 0
