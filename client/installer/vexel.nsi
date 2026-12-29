; Установщик лаунчера: VexelSetup-ВЕРСИЯ.exe. Собирается scripts/release.sh setup (makensis в Docker).
; Ставит файлы и запускает мастер (ClubShell.exe -setup). Повторный запуск обновляет, настройки остаются.
; Тихо, для многих ПК: положите рядом agent.json и запустите VexelSetup.exe /S — мастер не появится.
; /D=ПУТЬ (последним, без кавычек) — другая папка.
; /NOTUNE — не настраивать Windows (служба будет только проверять и показывать в панели, что не так).
Unicode true
Target amd64-unicode
SetCompressor /SOLID lzma
RequestExecutionLevel admin
!include MUI2.nsh
!include FileFunc.nsh
!include Sections.nsh
!include "files.nsh" ; список файлов, создаёт release.sh

!define SERVICE "GCAgentWatchdog"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Vexel"

Name "Vexel"
OutFile "/out/VexelSetup-${VERSION}.exe"
InstallDir "$PROGRAMFILES64\Vexel"
BrandingText "Vexel ${VERSION}"
ShowInstDetails nevershow
ShowUninstDetails nevershow
VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=1049 "ProductName" "Vexel"
VIAddVersionKey /LANG=1049 "FileDescription" "Установка Vexel"
VIAddVersionKey /LANG=1049 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=1049 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=1049 "LegalCopyright" "Vexel"

!define MUI_ICON "vexel.ico"
!define MUI_UNICON "vexel.ico"
!define MUI_WELCOMEFINISHPAGE_BITMAP "side.bmp"
!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TITLE "Установка Vexel ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Лаунчер для игрового места. После установки этот компьютер подключится к панели клуба по коду.$\r$\n$\r$\nЗапускайте установку под той учётной записью Windows, под которой будут играть.$\r$\n$\r$\nЕсли Vexel уже установлен, он обновится, а настройки сохранятся."
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_PAGE_HEADER_TEXT "Настройка Windows"
!define MUI_PAGE_HEADER_SUBTEXT "Что ещё сделать на этом компьютере"
!define MUI_COMPONENTSPAGE_TEXT_TOP "Vexel выключит «быстрый запуск» Windows и энергосбережение сетевой карты: из-за них посреди игры пропадает интернет, а помогает только перезагрузка. Заодно разрешит включение по сети. Vexel будет следить, чтобы обновления Windows этого не вернули."
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "Russian"

Var Existed
Var Tune

; net stop дожидается остановки; sc stop — нет, и файлы остались бы заняты
!macro StopVexel
  nsExec::Exec '"$SYSDIR\net.exe" stop ${SERVICE}'
  Pop $0
  nsExec::Exec '"$SYSDIR\taskkill.exe" /F /IM ClubShell.exe'
  Pop $0
  Sleep 1500
!macroend

Function .onInit
  SetRegView 64
  SetShellVarContext all
  StrCpy $Existed 0
  StrCpy $Tune 0
  Call NoTuneOption
  ; уже стоит (в том числе поставлен старым способом, в произвольной папке) — обновляем там же
  ReadRegStr $0 HKLM "SYSTEM\CurrentControlSet\Services\${SERVICE}" "ImagePath"
  ${If} $0 != ""
    StrCpy $1 $0 1
    ${If} $1 == '"'
      StrCpy $0 $0 "" 1
      StrCpy $0 $0 -1
    ${EndIf}
    ${GetParent} $0 $1
    ${If} ${FileExists} "$1\ClubShell.exe"
      StrCpy $Existed 1
      ${If} $INSTDIR == "$PROGRAMFILES64\Vexel" ; папку не указали через /D
        StrCpy $INSTDIR $1
      ${EndIf}
    ${EndIf}
  ${EndIf}
FunctionEnd

Function un.onInit
  SetRegView 64
  SetShellVarContext all
FunctionEnd

Section "Настроить Windows для клуба (рекомендуется)" SecTune
  StrCpy $Tune 1
SectionEnd

Section "Vexel" SecMain
  SectionIn RO
  !insertmacro StopVexel
  RMDir /r "$INSTDIR\.update" ; недокачанное автообновление от прежней версии
  !insertmacro VexelFiles
  SetOutPath "$INSTDIR"

  ; без галочки служба только проверяет Windows (WindowsTuning.OffMarker)
  ${If} $Tune == 1
    Delete "$INSTDIR\no-windows-tuning"
  ${Else}
    FileOpen $1 "$INSTDIR\no-windows-tuning" w
    FileClose $1
  ${EndIf}

  ; в Program Files игровой пользователь не пишет, а обложки игр лаунчер кэширует сам
  CreateDirectory "$INSTDIR\games"
  CreateDirectory "$INSTDIR\covers"
  nsExec::Exec '"$SYSDIR\icacls.exe" "$INSTDIR\covers" /grant *S-1-5-32-545:(OI)(CI)M'
  Pop $0

  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortCut "$SMPROGRAMS\Настройка Vexel.lnk" "$INSTDIR\ClubShell.exe" "-setup"
  WriteRegStr HKLM "${UNKEY}" "DisplayName" "Vexel"
  WriteRegStr HKLM "${UNKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "${UNKEY}" "Publisher" "Vexel"
  WriteRegStr HKLM "${UNKEY}" "DisplayIcon" "$INSTDIR\ClubShell.exe"
  WriteRegStr HKLM "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "${UNKEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKLM "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNKEY}" "NoRepair" 1

  ${If} ${Silent}
    ${If} ${FileExists} "$EXEDIR\agent.json"
    ${AndIf} $EXEDIR != $INSTDIR
      CopyFiles /SILENT "$EXEDIR\agent.json" "$INSTDIR\agent.json"
    ${EndIf}
    ExecWait '"$INSTDIR\ClubShell.exe" -install -quiet' $0
  ${Else}
    HideWindow
    ExecWait '"$INSTDIR\ClubShell.exe" -setup -from "$EXEDIR\agent.json"' $0
  ${EndIf}

  ${If} $0 != 0
    ${If} $Existed == 1 ; мастер закрыли: прежняя служба продолжает работать
      nsExec::Exec '"$SYSDIR\net.exe" start ${SERVICE}'
      Pop $1
    ${EndIf}
    MessageBox MB_OK|MB_ICONINFORMATION "Файлы установлены, но настройка не закончена.$\r$\nПродолжить можно в любой момент: «Пуск» → «Настройка Vexel»." /SD IDOK
    SetErrorLevel $0
  ${EndIf}
  SetAutoClose true
SectionEnd

; после секций: ${SecTune} известен только после её объявления
Function NoTuneOption
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} $0 "/NOTUNE" $1
  ${IfNot} ${Errors}
    !insertmacro UnselectSection ${SecTune}
  ${EndIf}
FunctionEnd

Section "Uninstall"
  ; сначала вернуть рабочий стол: без файлов, но с оболочкой Vexel игровой пользователь увидел бы чёрный экран
  ClearErrors
  ExecWait '"$INSTDIR\ClubShell.exe" -uninstall -quiet' $0
  ${If} ${Errors}
  ${OrIf} $0 != 0
    MessageBox MB_OK|MB_ICONSTOP "Не удалось выключить Vexel, поэтому файлы оставлены на месте.$\r$\nВойдите в Windows под игровой учётной записью и повторите удаление." /SD IDOK
    SetErrorLevel 1
    Abort
  ${EndIf}
  !insertmacro StopVexel
  !insertmacro VexelRemove
  RMDir /r "$INSTDIR\.update"
  RMDir /r "$INSTDIR\covers"
  Delete "$INSTDIR\agent.json"
  Delete "$INSTDIR\agent.log"
  Delete "$INSTDIR\watchdog.log"
  Delete "$INSTDIR\windows.json"
  Delete "$INSTDIR\no-windows-tuning"
  Delete "$INSTDIR\uninstall.exe"
  Delete "$SMPROGRAMS\Настройка Vexel.lnk"
  RMDir "$INSTDIR\games" ; ярлыки игр — владельца, удаляем только пустую папку
  RMDir "$INSTDIR"
  DeleteRegKey HKLM "${UNKEY}"
SectionEnd
