; MuseBridge Windows installer (NSIS).
;
; Community-standard shape for a personal desktop app: a single
; Setup.exe, per-user install under %LOCALAPPDATA%\Programs (no
; admin prompt, upgrades never need elevation), Start-menu and
; optional desktop shortcuts, a registered uninstaller in
; Settings -> Apps, and in-place upgrade over the previous
; version. User data lives in %AppData%\MuseBridge and is never
; touched by install, upgrade, or uninstall.
;
; Build (scripts/build-installer.ps1 does this on Windows/CI):
;   makensis /DVERSION=v0.4.54 /DVERNUM=0.4.54.0 \
;     /DPAYLOAD=<assembled package dir> /DOUTFILE=<Setup.exe> \
;     packaging/musebridge.nsi
; NSIS also cross-compiles on Linux, which is how the installer
; gets verified when no Windows machine is at hand.

Unicode True
!include "MUI2.nsh"
!include "LogicLib.nsh"

!ifndef VERSION
  !define VERSION "v0.0.0-dev"
!endif
!ifndef VERNUM
  !define VERNUM "0.0.0.0"
!endif
!ifndef PAYLOAD
  !error "PAYLOAD not defined: pass /DPAYLOAD=<package dir>"
!endif
!ifndef OUTFILE
  !define OUTFILE "MuseBridge-${VERSION}-Setup.exe"
!endif
!ifndef ICON
  !define ICON "..\cmd\musebridge\musebridge.ico"
!endif
!ifndef SIZE_KB
  !define SIZE_KB 0
!endif

Name "MuseBridge"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\Programs\MuseBridge"
InstallDirRegKey HKCU "Software\MuseBridge" "InstallDir"
; Per-user: no UAC prompt on install or upgrade.
RequestExecutionLevel user
SetCompressor /SOLID lzma
SetCompressorDictSize 64
BrandingText "MuseBridge ${VERSION}"
VIProductVersion "${VERNUM}"
VIAddVersionKey "ProductName" "MuseBridge"
VIAddVersionKey "FileDescription" "MuseBridge 安装程序"
VIAddVersionKey "FileVersion" "${VERNUM}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" "ASTACLE"

!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\musebridge.exe"
!define MUI_FINISHPAGE_RUN_TEXT "立即打开 MuseBridge"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "${PAYLOAD}\LICENSE"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH

!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

; If MuseBridge is running (it hides in the tray), its exe is
; locked and an upgrade would half-fail. Ask, then close it.
; Silent installs close it without asking.
!macro CloseRunningApp PROMPT
  nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq musebridge.exe" /NH | find /I "musebridge.exe"'
  Pop $0
  Pop $1
  ${If} $0 == 0
    !if "${PROMPT}" == "ask"
      IfSilent +3
      MessageBox MB_OKCANCEL|MB_ICONEXCLAMATION \
        "MuseBridge 正在运行（可能藏在托盘里）。安装前需要先关掉它，数据不会丢。$\n$\n点「确定」关掉并继续安装，点「取消」退出安装。" \
        IDOK +2
      Abort
    !endif
    ExecWait 'taskkill /IM musebridge.exe /T /F'
    Sleep 800
  ${EndIf}
!macroend

Function .onInit
  !insertmacro CloseRunningApp "ask"
FunctionEnd

Section "MuseBridge（必装）" SecMain
  SectionIn RO
  SetOutPath "$INSTDIR"
  ; Whole assembled package: musebridge.exe, launcher, elevated
  ; helper, installer\ (Node/npm/uv), README, LICENSE, version.
  File /r "${PAYLOAD}\*.*"
  CreateDirectory "$SMPROGRAMS\MuseBridge"
  CreateShortcut "$SMPROGRAMS\MuseBridge\MuseBridge.lnk" "$INSTDIR\musebridge.exe"
  CreateShortcut "$SMPROGRAMS\MuseBridge\卸载 MuseBridge.lnk" "$INSTDIR\Uninstall.exe"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "Software\MuseBridge" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "DisplayName" "MuseBridge"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "Publisher" "ASTACLE"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "DisplayIcon" "$INSTDIR\musebridge.exe"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "EstimatedSize" ${SIZE_KB}
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "NoModify" 1
  WriteRegDWORD HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge" \
    "NoRepair" 1
SectionEnd

Section /o "桌面快捷方式" SecDesktop
  CreateShortcut "$DESKTOP\MuseBridge.lnk" "$INSTDIR\musebridge.exe"
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecMain} "MuseBridge 本体和自带安装器，装到当前用户目录，不用管理员权限。"
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "在桌面放一个 MuseBridge 快捷方式。"
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Function un.onInit
  !insertmacro CloseRunningApp "silent"
FunctionEnd

Section "Uninstall"
  Delete "$SMPROGRAMS\MuseBridge\MuseBridge.lnk"
  Delete "$SMPROGRAMS\MuseBridge\卸载 MuseBridge.lnk"
  RMDir "$SMPROGRAMS\MuseBridge"
  Delete "$DESKTOP\MuseBridge.lnk"
  RMDir /r "$INSTDIR"
  DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Uninstall\MuseBridge"
  DeleteRegKey HKCU "Software\MuseBridge"
  ; %AppData%\MuseBridge (accounts, tasks, logs, downloaded
  ; tools) is deliberately kept so reinstalling picks up where
  ; the user left off.
  MessageBox MB_OK|MB_ICONINFORMATION \
    "MuseBridge 已卸载。你的数据还留着（%AppData%\MuseBridge），重装后账号和任务都还在；想彻底删掉，手动删那个文件夹。" /SD IDOK
SectionEnd
