Unicode true
ManifestDPIAware true

####
## VeePeeEn installer (NSIS). Built by `wails build -nsis` (Wails runs makensis in this folder and
## passes -DARG_WAILS_AMD64_BINARY=<abs path to VeePeeEn.exe>), or by hand / in CI:
##   makensis -DARG_WAILS_AMD64_BINARY=..\..\bin\VeePeeEn.exe build\windows\installer\project.nsi
## The script is self-contained (it does not need the generated wails_tools.nsh).
##
## - per-user install to %LOCALAPPDATA%\Programs\VeePeeEn, no UAC prompt for the installer itself
##   (VeePeeEn.exe still asks for admin when it starts, TUN mode needs it)
## - sing-box.exe (+ libcronet.dll when present) next to VeePeeEn.exe
## - openvpn\ : official OpenVPN 2.6 (openvpn.exe, OpenSSL DLLs, tapctl.exe) + the signed tap-windows6
##   and ovpn-dco driver packages, used by the OpenVPN section (drivers are installed on first connect)
## - Start Menu + Desktop shortcuts, uninstaller, Apps & features entry
## - upgrade in place: closes a running VeePeeEn first
## - silent: /S (the in-app updater runs "setup.exe /S /UPDATE"); after a silent install VeePeeEn is
##   started again unless /NORUN is given
####

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"
!include "x64.nsh"
!include "WinVer.nsh"

!define PRODUCT_NAME "VeePeeEn"
!define PRODUCT_EXE "VeePeeEn.exe"
!define PUBLISHER "VeePeeEn"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\VeePeeEn"
!define APP_KEY "Software\VeePeeEn"

!ifndef INFO_PRODUCTVERSION
  !searchparse /file "..\..\..\wails.json" `"productVersion": "` INFO_PRODUCTVERSION `"`
!endif
!ifndef ARG_WAILS_AMD64_BINARY
  !define ARG_WAILS_AMD64_BINARY "..\..\bin\VeePeeEn.exe"
!endif
# sing-box.exe / libcronet.dll and the openvpn\ folder are downloaded by CI into the repo root
!ifndef SIDECAR_DIR
  !define SIDECAR_DIR "..\..\.."
!endif

Name "${PRODUCT_NAME}"
OutFile "..\..\bin\VeePeeEn-${INFO_PRODUCTVERSION}-setup.exe"
InstallDir "$LOCALAPPDATA\Programs\VeePeeEn"
InstallDirRegKey HKCU "${APP_KEY}" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma
ShowInstDetails nevershow
ShowUninstDetails nevershow
BrandingText "VeePeeEn ${INFO_PRODUCTVERSION}"

VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion "${INFO_PRODUCTVERSION}.0"
VIAddVersionKey "CompanyName" "${PUBLISHER}"
VIAddVersionKey "FileDescription" "VeePeeEn Setup"
VIAddVersionKey "ProductName" "${PRODUCT_NAME}"
VIAddVersionKey "ProductVersion" "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion" "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright" "MIT"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Start VeePeeEn"
!define MUI_FINISHPAGE_RUN_FUNCTION LaunchApp

!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Var IsUpgrade

# ---------------------------------------------------------------------------------------------
# Running-app handling (shared by installer and uninstaller)
# ---------------------------------------------------------------------------------------------

# $R0 = 1 when VeePeeEn.exe or sing-box.exe in $INSTDIR is in use (a running image can't be opened
# for writing), else 0.
!macro DEFINE_ISLOCKED PFX
Function ${PFX}IsLocked
  StrCpy $R0 0
  ${If} ${FileExists} "$INSTDIR\${PRODUCT_EXE}"
    ClearErrors
    FileOpen $0 "$INSTDIR\${PRODUCT_EXE}" a
    ${If} ${Errors}
      StrCpy $R0 1
    ${Else}
      FileClose $0
    ${EndIf}
  ${EndIf}
  ${If} $R0 == 0
  ${AndIf} ${FileExists} "$INSTDIR\sing-box.exe"
    ClearErrors
    FileOpen $0 "$INSTDIR\sing-box.exe" a
    ${If} ${Errors}
      StrCpy $R0 1
    ${Else}
      FileClose $0
    ${EndIf}
  ${EndIf}
  ${If} $R0 == 0
  ${AndIf} ${FileExists} "$INSTDIR\openvpn\openvpn.exe"
    ClearErrors
    FileOpen $0 "$INSTDIR\openvpn\openvpn.exe" a
    ${If} ${Errors}
      StrCpy $R0 1
    ${Else}
      FileClose $0
    ${EndIf}
  ${EndIf}
FunctionEnd
!macroend
!insertmacro DEFINE_ISLOCKED ""
!insertmacro DEFINE_ISLOCKED "un."

# Waits for / closes a running VeePeeEn. $R0 = 0 when the files are free, 1 when still in use.
#  1. up to ~6 s for an app that is quitting by itself (the in-app updater quits right after
#     starting this installer, disconnecting the tunnel first)
#  2. polite close (WM_CLOSE -> VeePeeEn disconnects and restores the system proxy), ~6 s
#  3. force kill VeePeeEn and any sing-box started from this folder
#  4. interactive: ask to close it and retry (an elevated VeePeeEn can't be closed from here)
!macro DEFINE_CLOSEAPP PFX
Function ${PFX}CloseApp
  StrCpy $R1 0
  wait_self:
    Call ${PFX}IsLocked
    ${If} $R0 == 0
      Return
    ${EndIf}
    IntOp $R1 $R1 + 1
    Sleep 500
    IntCmp $R1 12 0 wait_self 0

  DetailPrint "Closing VeePeeEn..."
  nsExec::Exec `"$SYSDIR\taskkill.exe" /IM ${PRODUCT_EXE}`
  Pop $0
  StrCpy $R1 0
  wait_polite:
    Call ${PFX}IsLocked
    ${If} $R0 == 0
      Return
    ${EndIf}
    IntOp $R1 $R1 + 1
    Sleep 500
    IntCmp $R1 12 0 wait_polite 0

  nsExec::Exec `"$SYSDIR\taskkill.exe" /F /T /IM ${PRODUCT_EXE}`
  Pop $0
  nsExec::Exec `"$SYSDIR\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -NonInteractive -Command "Get-Process sing-box,openvpn -ErrorAction SilentlyContinue | Where-Object { $$_.Path -like '$INSTDIR\*' } | Stop-Process -Force"`
  Pop $0
  Sleep 1500

  retry:
    Call ${PFX}IsLocked
    ${If} $R0 == 0
      Return
    ${EndIf}
    IfSilent 0 +2
      Return
    MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "VeePeeEn is still running.$\r$\n$\r$\nClose VeePeeEn (disconnect and close its window), then press Retry." IDRETRY retry
FunctionEnd
!macroend
!insertmacro DEFINE_CLOSEAPP ""
!insertmacro DEFINE_CLOSEAPP "un."

# ---------------------------------------------------------------------------------------------
# Install
# ---------------------------------------------------------------------------------------------

Function .onInit
  SetShellVarContext current
  ${IfNot} ${AtLeastWin10}
  ${OrIfNot} ${IsNativeAMD64}
    IfSilent +2
      MessageBox MB_OK|MB_ICONSTOP "VeePeeEn needs 64-bit Windows 10 or later."
    SetErrorLevel 64
    Quit
  ${EndIf}
  StrCpy $IsUpgrade 0
  ReadRegStr $0 HKCU "${APP_KEY}" "InstallDir"
  ${If} $0 != ""
  ${AndIf} ${FileExists} "$0\${PRODUCT_EXE}"
    StrCpy $IsUpgrade 1
  ${EndIf}
FunctionEnd

Function LaunchApp
  # ShellExecute (not CreateProcess): VeePeeEn.exe's manifest requires admin, so Windows shows
  # the UAC prompt (or starts it directly when this installer already runs elevated).
  ExecShell "open" "$INSTDIR\${PRODUCT_EXE}"
FunctionEnd

Function WebView2
  # WebView2 ships with Windows 11 and current Windows 10; install it only when missing.
  SetRegView 64
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${EndIf}
  SetRegView lastused
  ${If} $0 != ""
  ${AndIf} $0 != "0.0.0.0"
    Return
  ${EndIf}
  !if /FileExists "tmp\MicrosoftEdgeWebview2Setup.exe"
    DetailPrint "Installing the WebView2 runtime..."
    InitPluginsDir
    SetOutPath "$PLUGINSDIR"
    File "tmp\MicrosoftEdgeWebview2Setup.exe"
    ExecWait '"$PLUGINSDIR\MicrosoftEdgeWebview2Setup.exe" /silent /install'
  !else
    DetailPrint "WebView2 runtime not found; install it from https://go.microsoft.com/fwlink/p/?LinkId=2124703"
  !endif
FunctionEnd

Section "VeePeeEn" SecMain
  SectionIn RO
  SetShellVarContext current

  Call CloseApp
  ${If} $R0 == 1
    DetailPrint "VeePeeEn is still running, cannot replace its files."
    SetErrorLevel 2
    Abort "VeePeeEn is still running."
  ${EndIf}

  Call WebView2

  SetOutPath "$INSTDIR"
  File "/oname=${PRODUCT_EXE}" "${ARG_WAILS_AMD64_BINARY}"
  File "${SIDECAR_DIR}\sing-box.exe"
  !if /FileExists "${SIDECAR_DIR}\libcronet.dll"
    File "${SIDECAR_DIR}\libcronet.dll"
  !endif
  # OpenVPN section: official openvpn.exe + DLLs + tapctl.exe + driver packages
  !if /FileExists "${SIDECAR_DIR}\openvpn\openvpn.exe"
    RMDir /r "$INSTDIR\openvpn"
    SetOutPath "$INSTDIR\openvpn"
    File /r "${SIDECAR_DIR}\openvpn\*.*"
    SetOutPath "$INSTDIR"
  !else
    !warning "openvpn\openvpn.exe not found: the installer will not contain OpenVPN"
  !endif

  WriteUninstaller "$INSTDIR\uninstall.exe"

  # Start Menu always; Desktop on a fresh install, or refreshed if the user kept it
  CreateShortCut "$SMPROGRAMS\${PRODUCT_NAME}.lnk" "$INSTDIR\${PRODUCT_EXE}" "" "$INSTDIR\${PRODUCT_EXE}" 0
  ${If} $IsUpgrade == 0
  ${OrIf} ${FileExists} "$DESKTOP\${PRODUCT_NAME}.lnk"
    CreateShortCut "$DESKTOP\${PRODUCT_NAME}.lnk" "$INSTDIR\${PRODUCT_EXE}" "" "$INSTDIR\${PRODUCT_EXE}" 0
  ${EndIf}

  WriteRegStr HKCU "${APP_KEY}" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${APP_KEY}" "Version" "${INFO_PRODUCTVERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${PRODUCT_NAME}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${INFO_PRODUCTVERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${PRODUCT_EXE}"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" "$0"
SectionEnd

Function .onInstSuccess
  # silent installs (the in-app updater) restart VeePeeEn unless /NORUN was passed
  IfSilent 0 done
    ${GetParameters} $0
    ClearErrors
    ${GetOptions} $0 "/NORUN" $1
    IfErrors 0 done
    Call LaunchApp
  done:
FunctionEnd

# ---------------------------------------------------------------------------------------------
# Uninstall
# ---------------------------------------------------------------------------------------------

Function un.onInit
  SetShellVarContext current
FunctionEnd

Section "Uninstall"
  SetShellVarContext current
  Call un.CloseApp
  ${If} $R0 == 1
    SetErrorLevel 2
    Abort "VeePeeEn is still running."
  ${EndIf}

  Delete "$INSTDIR\${PRODUCT_EXE}"
  Delete "$INSTDIR\sing-box.exe"
  Delete "$INSTDIR\libcronet.dll"
  RMDir /r "$INSTDIR\openvpn"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"

  Delete "$SMPROGRAMS\${PRODUCT_NAME}.lnk"
  Delete "$DESKTOP\${PRODUCT_NAME}.lnk"

  # WebView2 cache (Wails keeps it in %APPDATA%\VeePeeEn.exe)
  RMDir /r "$APPDATA\${PRODUCT_EXE}"
  # downloaded updates
  RMDir /r "$TEMP\VeePeeEn-update"

  # settings, subscriptions and test results (%APPDATA%\VeePeeEn): ask; kept on silent uninstall
  IfSilent keepdata
    MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "Also delete your VeePeeEn settings, subscriptions and test results?" IDNO keepdata
    RMDir /r "$APPDATA\VeePeeEn"
  keepdata:

  DeleteRegKey HKCU "${UNINST_KEY}"
  DeleteRegKey HKCU "${APP_KEY}"
SectionEnd
