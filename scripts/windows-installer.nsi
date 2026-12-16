; Windows installer for AI Sessions Dashboard (NSIS 3).
;
;   makensis -DVERSION=3.2.5 -DEXE=dist/dashboard.exe [-DOUTFILE=dist/ai-sessions-dashboard-setup.exe] scripts/windows-installer.nsi
;
; Per-user install, no admin rights: %LOCALAPPDATA%\Programs\AI Sessions Dashboard,
; a Start-menu shortcut (desktop shortcut optional), and an uninstaller listed in
; "Apps & features" (HKCU). Silent: setup.exe /S [/D=C:\path], uninstall.exe /S.

Unicode true
!include "MUI2.nsh"

!ifndef VERSION
  !error "pass -DVERSION=x.y.z"
!endif
!ifndef EXE
  !error "pass -DEXE=path\to\dashboard.exe"
!endif
!ifndef OUTFILE
  !define OUTFILE "..\dist\ai-sessions-dashboard-setup.exe"
!endif

!define APPNAME   "AI Sessions Dashboard"
!define APPEXE    "dashboard.exe"
!define PUBLISHER "artur-faizov"
!define URL       "https://github.com/artur-faizov/AI-sessions-dashboard"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\AISessionsDashboard"

Name "${APPNAME}"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\Programs\${APPNAME}"
InstallDirRegKey HKCU "${UNINSTKEY}" "InstallLocation"
RequestExecutionLevel user
ManifestDPIAware true
SetCompressor /SOLID lzma
BrandingText "${APPNAME} ${VERSION}"

!define MUI_ICON   "AppIcon.ico"
!define MUI_UNICON "AppIcon.ico"
!define MUI_ABORTWARNING
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APPEXE}"
!define MUI_FINISHPAGE_RUN_TEXT "Start ${APPNAME}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

; Stops a dashboard started from this install dir (not other copies, e.g. the
; one bundled with the JetBrains plugin) so its exe can be replaced or deleted.
; Win32_Process, not Get-Process: this 32-bit installer's PowerShell can't read
; the path of a 64-bit process from Get-Process.
!macro StopDashboard
  nsExec::Exec `powershell -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "Get-CimInstance Win32_Process | Where-Object { $$_.ExecutablePath -eq '$INSTDIR\${APPEXE}' } | ForEach-Object { Stop-Process -Id $$_.ProcessId -Force }; Start-Sleep -Milliseconds 500"`
  Pop $0
!macroend

Section "${APPNAME}" SecMain
  SectionIn RO
  SetShellVarContext current
  !insertmacro StopDashboard
  SetOutPath "$INSTDIR"
  SetOverwrite on
  File "/oname=${APPEXE}" "${EXE}"
  File "AppIcon.ico"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  CreateShortCut "$SMPROGRAMS\${APPNAME}.lnk" "$INSTDIR\${APPEXE}" "" "$INSTDIR\AppIcon.ico" 0

  WriteRegStr   HKCU "${UNINSTKEY}" "DisplayName"          "${APPNAME}"
  WriteRegStr   HKCU "${UNINSTKEY}" "DisplayVersion"       "${VERSION}"
  WriteRegStr   HKCU "${UNINSTKEY}" "Publisher"            "${PUBLISHER}"
  WriteRegStr   HKCU "${UNINSTKEY}" "URLInfoAbout"         "${URL}"
  WriteRegStr   HKCU "${UNINSTKEY}" "DisplayIcon"          "$INSTDIR\AppIcon.ico"
  WriteRegStr   HKCU "${UNINSTKEY}" "InstallLocation"      "$INSTDIR"
  WriteRegStr   HKCU "${UNINSTKEY}" "UninstallString"      '"$INSTDIR\uninstall.exe"'
  WriteRegStr   HKCU "${UNINSTKEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "EstimatedSize" 25000
SectionEnd

Section /o "Desktop shortcut" SecDesktop
  SetShellVarContext current
  CreateShortCut "$DESKTOP\${APPNAME}.lnk" "$INSTDIR\${APPEXE}" "" "$INSTDIR\AppIcon.ico" 0
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  !insertmacro StopDashboard
  Delete "$SMPROGRAMS\${APPNAME}.lnk"
  Delete "$DESKTOP\${APPNAME}.lnk"
  Delete "$INSTDIR\${APPEXE}"
  Delete "$INSTDIR\AppIcon.ico"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  ; the app window's WebView2 profile (src/winapp: cache, local storage)
  RMDir /r "$LOCALAPPDATA\${APPNAME}\WebView2"
  RMDir "$LOCALAPPDATA\${APPNAME}"
  DeleteRegKey HKCU "${UNINSTKEY}"
SectionEnd
