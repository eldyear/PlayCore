; Установщик сервера: VexelServerSetup-ВЕРСИЯ.exe. Собирается scripts/release.sh windows (makensis в Docker).
; Новый клуб, перенос данных из прежней папки с easylock.exe или обновление. Работу делает сам easylock.exe
; (-find, -setup, -remove — см. setup.go и setup_windows.go), здесь только окна и файлы.
; Тихо: VexelServerSetup.exe /S обновит установленный сервер или перенесёт запущенный; для нового клуба положите рядом .env.
Unicode true
Target amd64-unicode
SetCompressor /SOLID lzma
RequestExecutionLevel admin
!include MUI2.nsh
!include nsDialogs.nsh
!include LogicLib.nsh
!include TextFunc.nsh

!define SERVICE "VexelServer"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\VexelServer"

Name "Vexel Сервер"
OutFile "/out/VexelServerSetup-${VERSION}.exe"
InstallDir "$PROGRAMFILES64\Vexel Server"
BrandingText "Vexel ${VERSION}"
ShowInstDetails nevershow
ShowUninstDetails nevershow
VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=1049 "ProductName" "Vexel Сервер"
VIAddVersionKey /LANG=1049 "FileDescription" "Установка сервера Vexel"
VIAddVersionKey /LANG=1049 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=1049 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=1049 "LegalCopyright" "Vexel"

Var Mode    ; new | import | upgrade
Var From
Var Club
Var User
Var Pass
Var Port
Var Report
Var hImport
Var hNew
Var hFrom
Var hClub
Var hUser
Var hPass
Var hPass2
Var hPort

!define MUI_ICON "/assets/vexel.ico"
!define MUI_UNICON "/assets/vexel.ico"
!define MUI_WELCOMEFINISHPAGE_BITMAP "/assets/side.bmp"
!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TITLE "Сервер Vexel ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Панель администратора, касса и учёт времени. Ставится на один компьютер клуба, обычно на ПК администратора. На игровые места ставится другой установщик, VexelSetup.$\r$\n$\r$\nСервер будет запускаться вместе с Windows, даже если никто не вошёл в систему.$\r$\n$\r$\nЕсли Vexel уже работает, клиенты, касса и настройки сохранятся."
!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_PRE DirPre
!insertmacro MUI_PAGE_DIRECTORY
Page custom ChoicePage ChoiceLeave
Page custom ClubPage ClubLeave
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TITLE "Сервер работает"
!define MUI_FINISHPAGE_TEXT "$Report"
!define MUI_FINISHPAGE_TEXT_LARGE
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_TEXT "Открыть панель"
!define MUI_FINISHPAGE_RUN_FUNCTION OpenPanel
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "Russian"

Function OpenPanel
  ExecShell "open" "http://localhost:$Port"
FunctionEnd

Function .onInit
  SetRegView 64
  SetShellVarContext all
  StrCpy $Port "8080"
  StrCpy $User "admin"
  InitPluginsDir
  ReadRegStr $0 HKLM "SYSTEM\CurrentControlSet\Services\${SERVICE}" "ImagePath"
  ReadRegStr $1 HKLM "${UNKEY}" "InstallLocation"
  ${If} $0 != ""
  ${AndIf} ${FileExists} "$1\easylock.exe"
    StrCpy $INSTDIR $1
    StrCpy $Mode "upgrade"
    Return
  ${EndIf}
  ; сервер, поставленный по-старому: просто запущенный easylock.exe
  File "/oname=$PLUGINSDIR\find.exe" "/src/easylock.exe"
  ExecWait '"$PLUGINSDIR\find.exe" -find "$PLUGINSDIR\found.txt"' $0
  ${If} ${FileExists} "$PLUGINSDIR\found.txt"
    FileOpen $0 "$PLUGINSDIR\found.txt" r
    FileReadUTF16LE $0 $From
    FileClose $0
  ${EndIf}
FunctionEnd

Function DirPre
  ${If} $Mode == "upgrade"
    Abort
  ${EndIf}
FunctionEnd

; в папке уже есть база: сервер удаляли, данные остались
!macro DetectData
  ${If} $Mode != "upgrade"
  ${AndIf} ${FileExists} "$INSTDIR\data\readyboard.db"
    StrCpy $Mode "upgrade"
  ${EndIf}
!macroend

Function ChoicePage
  !insertmacro DetectData
  ${If} $Mode == "upgrade"
    Abort
  ${EndIf}
  !insertmacro MUI_HEADER_TEXT "Данные клуба" "Клиенты, касса, тарифы и настройки"
  nsDialogs::Create 1018
  Pop $0
  ${NSD_CreateRadioButton} 0 0 100% 12u "Перенести данные из прежней папки Vexel"
  Pop $hImport
  ${NSD_CreateDirRequest} 12u 16u 78% 13u "$From"
  Pop $hFrom
  ${NSD_CreateBrowseButton} 84% 16u 16% 13u "Обзор…"
  Pop $0
  ${NSD_OnClick} $0 BrowseFrom
  ${If} $From != ""
    ${NSD_CreateLabel} 12u 33u 95% 28u "Прежний сервер сейчас запущен из этой папки. Он будет остановлен на минуту, данные скопируются, а сама папка останется запасной копией."
  ${Else}
    ${NSD_CreateLabel} 12u 33u 95% 28u "Папка, где лежат easylock.exe и data. Данные скопируются, а сама папка останется запасной копией."
  ${EndIf}
  Pop $0
  ${NSD_CreateRadioButton} 0 70u 100% 12u "Новый клуб, начать с чистой базы"
  Pop $hNew
  ${If} $Mode == "new"
  ${OrIf} $From == ""
  ${AndIf} $Mode != "import"
    ${NSD_Check} $hNew
  ${Else}
    ${NSD_Check} $hImport
  ${EndIf}
  nsDialogs::Show
FunctionEnd

Function BrowseFrom
  ${NSD_GetText} $hFrom $0
  nsDialogs::SelectFolderDialog "Папка прежнего сервера Vexel" $0
  Pop $0
  ${If} $0 != error
    ${NSD_SetText} $hFrom $0
    ${NSD_Check} $hImport
    ${NSD_Uncheck} $hNew
  ${EndIf}
FunctionEnd

Function ChoiceLeave
  ${NSD_GetText} $hFrom $From
  ${NSD_GetState} $hImport $0
  ${If} $0 == ${BST_CHECKED}
    StrCpy $Mode "import"
    ${IfNot} ${FileExists} "$From\data\*.*"
    ${AndIfNot} ${FileExists} "$From\.env"
      MessageBox MB_OK|MB_ICONEXCLAMATION "В этой папке нет данных Vexel. Укажите папку, где лежат easylock.exe и data."
      Abort
    ${EndIf}
  ${Else}
    StrCpy $Mode "new"
  ${EndIf}
FunctionEnd

Function ClubPage
  ${If} $Mode != "new"
    Abort
  ${EndIf}
  !insertmacro MUI_HEADER_TEXT "Новый клуб" "Логин и пароль понадобятся для входа в панель"
  nsDialogs::Create 1018
  Pop $0
  !macro Field Y LABEL KIND VAR VALUE
    ${NSD_CreateLabel} 0 ${Y}u 35% 12u "${LABEL}"
    Pop $0
    ${NSD_Create${KIND}} 36% ${Y}u 60% 13u "${VALUE}"
    Pop ${VAR}
  !macroend
  !insertmacro Field 0 "Название клуба" Text $hClub "$Club"
  !insertmacro Field 22 "Логин владельца" Text $hUser "$User"
  !insertmacro Field 44 "Пароль" Password $hPass "$Pass"
  !insertmacro Field 66 "Пароль ещё раз" Password $hPass2 "$Pass"
  !insertmacro Field 88 "Порт" Number $hPort "$Port"
  ${NSD_CreateLabel} 36% 104u 60% 20u "Менять не нужно, если 8080 не занят другой программой."
  Pop $0
  ${NSD_SetFocus} $hClub
  nsDialogs::Show
FunctionEnd

Function ClubLeave
  ${NSD_GetText} $hClub $Club
  ${NSD_GetText} $hUser $User
  ${NSD_GetText} $hPass $Pass
  ${NSD_GetText} $hPass2 $1
  ${NSD_GetText} $hPort $Port
  ${If} $Club == ""
  ${OrIf} $User == ""
    MessageBox MB_OK|MB_ICONEXCLAMATION "Укажите название клуба и логин."
    Abort
  ${EndIf}
  StrLen $0 $Pass
  ${If} $0 < 6
    MessageBox MB_OK|MB_ICONEXCLAMATION "Пароль — не короче 6 символов."
    Abort
  ${EndIf}
  ${If} $Pass S!= $1
    MessageBox MB_OK|MB_ICONEXCLAMATION "Пароли не совпадают."
    Abort
  ${EndIf}
  ${If} $Port < 1
  ${OrIf} $Port > 65535
    MessageBox MB_OK|MB_ICONEXCLAMATION "Порт — число от 1 до 65535, обычно 8080."
    Abort
  ${EndIf}
FunctionEnd

Section "Vexel Server"
  !insertmacro DetectData
  ${If} ${Silent}
  ${AndIf} $Mode == ""
    ${If} $From != ""
      StrCpy $Mode "import"
    ${ElseIf} ${FileExists} "$EXEDIR\.env"
      StrCpy $Mode "upgrade" ; пользователь и пароль — из .env, их создаст сам сервер
      CreateDirectory "$INSTDIR"
      CopyFiles /SILENT "$EXEDIR\.env" "$INSTDIR\.env"
    ${Else}
      SetErrorLevel 2
      Abort
    ${EndIf}
  ${EndIf}

  ; net stop дожидается остановки, иначе файл был бы занят
  nsExec::Exec '"$SYSDIR\net.exe" stop ${SERVICE}'
  Pop $0
  SetOutPath "$INSTDIR"
  File "/src/easylock.exe"
  ; в базе и настройках — хеши паролей и ключ Telegram: обычным пользователям ПК они не нужны
  CreateDirectory "$INSTDIR\data"
  nsExec::Exec '"$SYSDIR\icacls.exe" "$INSTDIR\data" /inheritance:r /grant:r *S-1-5-18:(OI)(CI)F *S-1-5-32-544:(OI)(CI)F'
  Pop $0

  FileOpen $0 "$PLUGINSDIR\setup.txt" w
  FileWriteUTF16LE /BOM $0 "mode=$Mode$\r$\n"
  FileWriteUTF16LE $0 "from=$From$\r$\n"
  FileWriteUTF16LE $0 "club=$Club$\r$\n"
  FileWriteUTF16LE $0 "user=$User$\r$\n"
  FileWriteUTF16LE $0 "pass=$Pass$\r$\n"
  FileWriteUTF16LE $0 "port=$Port$\r$\n"
  FileClose $0
  DetailPrint "Настройка сервера, до двух минут…"
  ClearErrors
  ExecWait '"$INSTDIR\easylock.exe" -setup "$PLUGINSDIR\setup.txt" "$PLUGINSDIR\result.txt"' $1
  ${If} ${Errors}
    StrCpy $1 1
  ${EndIf}
  Delete "$PLUGINSDIR\setup.txt" ; в нём пароль
  ${If} ${FileExists} "$INSTDIR\.env"
    nsExec::Exec '"$SYSDIR\icacls.exe" "$INSTDIR\.env" /inheritance:r /grant:r *S-1-5-18:F *S-1-5-32-544:F'
    Pop $0
  ${EndIf}

  StrCpy $Report ""
  ${If} ${FileExists} "$PLUGINSDIR\result.txt"
    FileOpen $0 "$PLUGINSDIR\result.txt" r
    FileReadUTF16LE $0 $2
    ${TrimNewLines} $2 $2
    ${If} $2 != ""
      StrCpy $Port $2
    ${EndIf}
    ClearErrors
    ${Do}
      FileReadUTF16LE $0 $2
      ${If} ${Errors} ; проверка сбрасывает флаг, поэтому она одна
        ${ExitDo}
      ${EndIf}
      ${TrimNewLines} $2 $2
      StrCpy $Report "$Report$2$\r$\n"
    ${Loop}
    FileClose $0
  ${EndIf}

  ${If} $1 != 0
    MessageBox MB_OK|MB_ICONSTOP "Сервер не установлен.$\r$\n$\r$\n$Report" /SD IDOK
    SetErrorLevel 1
    Abort
  ${EndIf}

  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteINIStr "$SMPROGRAMS\Панель Vexel.url" "InternetShortcut" "URL" "http://localhost:$Port"
  WriteINIStr "$SMPROGRAMS\Панель Vexel.url" "InternetShortcut" "IconFile" "$INSTDIR\easylock.exe"
  WriteINIStr "$SMPROGRAMS\Панель Vexel.url" "InternetShortcut" "IconIndex" "0"
  CopyFiles /SILENT "$SMPROGRAMS\Панель Vexel.url" "$DESKTOP\Панель Vexel.url"
  WriteRegStr HKLM "${UNKEY}" "DisplayName" "Vexel Сервер"
  WriteRegStr HKLM "${UNKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "${UNKEY}" "Publisher" "Vexel"
  WriteRegStr HKLM "${UNKEY}" "DisplayIcon" "$INSTDIR\easylock.exe"
  WriteRegStr HKLM "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "${UNKEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKLM "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNKEY}" "NoRepair" 1
SectionEnd

Function un.onInit
  SetRegView 64
  SetShellVarContext all
FunctionEnd

Section "Uninstall"
  ClearErrors
  ExecWait '"$INSTDIR\easylock.exe" -remove' $0
  ${If} ${Errors}
  ${OrIf} $0 != 0
    MessageBox MB_OK|MB_ICONSTOP "Не удалось остановить сервер, файлы оставлены на месте." /SD IDOK
    SetErrorLevel 1
    Abort
  ${EndIf}
  Delete "$INSTDIR\easylock.exe"
  Delete "$INSTDIR\easylock.log"
  Delete "$INSTDIR\uninstall.exe"
  Delete "$SMPROGRAMS\Панель Vexel.url"
  Delete "$DESKTOP\Панель Vexel.url"
  DeleteRegKey HKLM "${UNKEY}"
  ; клиентов и кассу не удаляем никогда: это решает владелец
  ${If} ${FileExists} "$INSTDIR\data\*.*"
    MessageBox MB_OK|MB_ICONINFORMATION "Сервер удалён. Клиенты, касса и настройки остались в папке$\r$\n$INSTDIR$\r$\n$\r$\nПри новой установке в эту же папку они подхватятся." /SD IDOK
  ${Else}
    Delete "$INSTDIR\.env"
    RMDir "$INSTDIR"
  ${EndIf}
SectionEnd
