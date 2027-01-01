@echo off
setlocal DisableDelayedExpansion
if exist "%~dp0.scratch\bin\blood.exe" set "PATH=%PATH%;%~dp0.scratch\bin"
if exist "%~dp0.scratch\llvm20\bin\clang.exe" set "PATH=%PATH%;%~dp0.scratch\llvm20\bin"
set "sdk_name=blood-test-sdk-10.0.19041.5"
set "sdk=%~dp0.scratch\%sdk_name%"
if /i "%~1"=="setup-test-sdk" goto setup
if /i not "%~1"=="test" goto run
if not defined LIB if /i "%PROCESSOR_ARCHITECTURE%"=="AMD64" if exist "%sdk%\c\um\x64\winsqlite3.lib" call :test_libs
set "lanes="
if not defined BLOOD_JOBS if "%~2"=="" for %%D in ("%~dp0" "%~dp0native\blood\") do if /i "%CD%\"=="%%~D" set "lanes=1"
if not defined BLOOD_JOBS set "BLOOD_JOBS=1"
for %%G in (git.exe) do set "git_exe=%%~$PATH:G"
if /i not "%git_exe:~-12%"=="\cmd\git.exe" goto tests
set "git_bin=%git_exe:~0,-12%\mingw64\bin"
if exist "%git_bin%\git.exe" set "PATH=%git_bin%;%PATH%"
:tests
if defined lanes goto lanes
:run
blood.exe %*
exit /b %errorlevel%

:lanes
set /a "BLOOD_JOBS=NUMBER_OF_PROCESSORS/2"
if %BLOOD_JOBS% lss 1 set "BLOOD_JOBS=1"
if %BLOOD_JOBS% gtr 12 set "BLOOD_JOBS=12"
blood.exe test --skip-tag merge-queue
set "code=%errorlevel%"
set /a "BLOOD_JOBS=NUMBER_OF_PROCESSORS/4"
if %BLOOD_JOBS% lss 1 set "BLOOD_JOBS=1"
if %BLOOD_JOBS% gtr 4 set "BLOOD_JOBS=4"
blood.exe test --tag merge-queue
if errorlevel 1 set "code=%errorlevel%"
exit /b %code%

:test_libs
set "vswhere=%ProgramFiles(x86)%\Microsoft Visual Studio\Installer\vswhere.exe"
if not exist "%vswhere%" exit /b
set "vs="
for /f "usebackq delims=" %%V in (`"%vswhere%" -latest -products * -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath`) do set "vs=%%V"
if not defined vs exit /b
set "vc_version="
set /p vc_version=<"%vs%\VC\Auxiliary\Build\Microsoft.VCToolsVersion.default.txt"
set "vc=%vs%\VC\Tools\MSVC\%vc_version%\lib\x64"
if not exist "%vc%\vcruntime.lib" exit /b
set "LIB=%vc%;%sdk%\c\ucrt\x64;%sdk%\c\um\x64"
exit /b

:setup
if /i not "%PROCESSOR_ARCHITECTURE%"=="AMD64" exit /b 1
if exist "%sdk%\c\um\x64\winsqlite3.lib" exit /b 0
set "stage=%sdk%.%RANDOM%-%RANDOM%"
mkdir "%stage%" || exit /b 1
set "zip=%stage%\sdk.nupkg"
set "url=https://api.nuget.org/v3-flatcontainer/microsoft.windows.sdk.cpp.x64/10.0.19041.5/microsoft.windows.sdk.cpp.x64.10.0.19041.5.nupkg"
"%SystemRoot%\System32\curl.exe" -fsSL --proto "=https" -o "%zip%" "%url%" || goto failed
"%SystemRoot%\System32\certutil.exe" -hashfile "%zip%" SHA256 | "%SystemRoot%\System32\findstr.exe" /ix "ee8b7bc43ed58d17be795c8062ad32e355847aadad7dc8096cc04ccd1f2fdc2e" >nul || goto failed
"%SystemRoot%\System32\tar.exe" -xf "%zip%" -C "%stage%" c/um/x64 c/ucrt/x64 || goto failed
if not exist "%stage%\c\um\x64\winsqlite3.lib" goto failed
if not exist "%stage%\c\ucrt\x64\ucrt.lib" goto failed
del "%zip%" || goto failed
ren "%stage%" "%sdk_name%" && exit /b 0
:failed
rmdir /s /q "%stage%"
if exist "%sdk%\c\um\x64\winsqlite3.lib" exit /b 0
echo Failed to install verified Windows test libraries. 1>&2
exit /b 1
