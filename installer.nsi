; Lumistar installer. The program goes into its own folder named "Lumistar"; its data lives in
; %USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar. Uninstalling removes both folders and all registry entries.
Unicode true
ManifestDPIAware true
Name "Lumistar"
OutFile "Lumistar-Setup.exe"
InstallDir "$DESKTOP\Lumistar"
RequestExecutionLevel user
SetCompressor /SOLID lzma
ShowInstDetails nevershow

!include "MUI2.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"
!include "FileFunc.nsh"
!insertmacro GetParameters
!insertmacro GetSize
!insertmacro GetOptions
!insertmacro un.GetParameters
!insertmacro un.GetOptions
!insertmacro un.GetFileName

!define APPNAME "Lumistar"
!define VERSION "1.7.3"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Lumistar"
!define RUNKEY "Software\Microsoft\Windows\CurrentVersion\Run"

; Shown in the file properties of Lumistar-Setup.exe.
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "Lumistar"
VIAddVersionKey "FileDescription" "Lumistar Setup"
VIAddVersionKey "CompanyName" "fuwifur"
VIAddVersionKey "LegalCopyright" "Copyright (c) 2026 fuwifur. MIT License."
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"

!define MUI_ICON "setup.ico"
!define MUI_UNICON "setup.ico"
!define MUI_FINISHPAGE_RUN "$INSTDIR\Lumistar.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Launch Lumistar"

Var Choice        ; 1 Desktop, 2 Documents, 3 Program Files, 4 AppData Local Programs, 5 custom
Var CustomDir
Var Registered    ; 1 = standard installation, 0 = portable
Var Radio1
Var Radio2
Var Radio3
Var Radio4
Var PathLabel

Page custom LocationPage LocationLeave
!define MUI_COMPONENTSPAGE_TEXT_TOP "Choose which shortcuts Lumistar should create. Both are ticked by default; untick any you do not want."
!define MUI_COMPONENTSPAGE_TEXT_COMPLIST "Shortcuts:"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!define MUI_UNCONFIRMPAGE_TEXT_TOP "This deletes Lumistar completely: its folder with everything in it, its data folder, its shortcuts and its registry entries."
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  StrCpy $Choice 1
  StrCpy $CustomDir ""
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} $0 "/PROGRAMFILES" $1
  ${IfNot} ${Errors}
    ; Set here as well as on the location page, because a silent installation has no location page.
    StrCpy $Choice 3
    Call ResolveDir
    StrCpy $Registered 1
  ${EndIf}
FunctionEnd

; Works out $INSTDIR from the current choice. The folder is always named "Lumistar".
Function ResolveDir
  ${If} $Choice == 1
    StrCpy $INSTDIR "$DESKTOP\Lumistar"
  ${ElseIf} $Choice == 2
    StrCpy $INSTDIR "$DOCUMENTS\Lumistar"
  ${ElseIf} $Choice == 3
    StrCpy $INSTDIR "$PROGRAMFILES64\Lumistar"
  ${ElseIf} $Choice == 4
    StrCpy $INSTDIR "$LOCALAPPDATA\Programs\Lumistar"
  ${Else}
    StrCpy $INSTDIR "$CustomDir"
    StrCpy $0 "$INSTDIR" 1 -1
    ${If} $0 == "\"
      StrCpy $INSTDIR "$INSTDIR" -1
    ${EndIf}
    StrCpy $0 "$INSTDIR" 9 -9
    ${If} $0 != "\Lumistar"
      StrCpy $INSTDIR "$INSTDIR\Lumistar"
    ${EndIf}
  ${EndIf}
FunctionEnd

Function UpdateLabel
  Call ResolveDir
  ${NSD_SetText} $PathLabel "Lumistar will be installed to:$\r$\n$INSTDIR"
FunctionEnd

Function OnRadio
  Pop $0
  ${If} $0 == $Radio1
    StrCpy $Choice 1
  ${ElseIf} $0 == $Radio2
    StrCpy $Choice 2
  ${ElseIf} $0 == $Radio3
    StrCpy $Choice 3
  ${Else}
    StrCpy $Choice 4
  ${EndIf}
  Call UpdateLabel
FunctionEnd

Function OnCustom
  Pop $0
  nsDialogs::SelectFolderDialog "Choose the folder that should contain Lumistar" "$DOCUMENTS"
  Pop $0
  ${If} $0 != error
    StrCpy $CustomDir $0
    StrCpy $Choice 5
    ${NSD_Uncheck} $Radio1
    ${NSD_Uncheck} $Radio2
    ${NSD_Uncheck} $Radio3
    ${NSD_Uncheck} $Radio4
    Call UpdateLabel
  ${EndIf}
FunctionEnd

Function LocationPage
  !insertmacro MUI_HEADER_TEXT "Choose install location" "The program goes into the Lumistar folder below. Its data is always kept in $PROFILE\AppData\LocalLow\fuwifur\Lumistar."
  nsDialogs::Create 1018
  Pop $0

  ${NSD_CreateRadioButton} 0 0 100% 11u "Desktop  (Portable Installation)"
  Pop $Radio1
  ${NSD_AddStyle} $Radio1 ${WS_GROUP}
  ${NSD_OnClick} $Radio1 OnRadio
  ${NSD_CreateLabel} 12u 11u 100% 9u "$DESKTOP\Lumistar"
  Pop $0

  ${NSD_CreateRadioButton} 0 24u 100% 11u "Documents  (Portable Installation)"
  Pop $Radio2
  ${NSD_OnClick} $Radio2 OnRadio
  ${NSD_CreateLabel} 12u 35u 100% 9u "$DOCUMENTS\Lumistar"
  Pop $0

  ${NSD_CreateRadioButton} 0 48u 100% 11u "Program Files"
  Pop $Radio3
  ${NSD_OnClick} $Radio3 OnRadio
  ${NSD_CreateLabel} 12u 59u 100% 9u "$PROGRAMFILES64\Lumistar"
  Pop $0

  ${NSD_CreateRadioButton} 0 72u 100% 11u "AppData Local Programs"
  Pop $Radio4
  ${NSD_OnClick} $Radio4 OnRadio
  ${NSD_CreateLabel} 12u 83u 100% 9u "$LOCALAPPDATA\Programs\Lumistar"
  Pop $0

  ${NSD_CreateButton} 0 98u 132u 14u "Choose another location..."
  Pop $0
  ${NSD_OnClick} $0 OnCustom

  ${NSD_CreateLabel} 0 118u 100% 24u ""
  Pop $PathLabel

  ${If} $Choice == 3
    ${NSD_Check} $Radio3
  ${Else}
    ${NSD_Check} $Radio1
  ${EndIf}
  Call UpdateLabel
  nsDialogs::Show
FunctionEnd

; Sets $0 to 1 when the folder in $INSTDIR can be written to, otherwise 0.
Function CheckWritable
  StrCpy $2 0
  ${If} ${FileExists} "$INSTDIR\*.*"
    StrCpy $2 1
  ${EndIf}
  ClearErrors
  CreateDirectory "$INSTDIR"
  FileOpen $1 "$INSTDIR\.write-test" w
  ${If} ${Errors}
    StrCpy $0 0
  ${Else}
    FileClose $1
    Delete "$INSTDIR\.write-test"
    StrCpy $0 1
  ${EndIf}
  ${If} $2 == 0
    RMDir "$INSTDIR"
  ${EndIf}
FunctionEnd

; Asks a running Lumistar to close, so that it can leave the microphone muted, then ends it if it is still there.
!macro CloseLumistar
  FindWindow $0 "LumistarPanel"
  ${If} $0 != 0
    SendMessage $0 0x10 0 0 /TIMEOUT=3000
    Sleep 1500
  ${EndIf}
  nsExec::Exec 'taskkill /IM Lumistar.exe /F'
  Pop $0
  Sleep 400
!macroend

; Sets $0 to 1 when $INSTDIR may become Lumistar's own folder: it does not exist, is empty, or holds an earlier
; Lumistar and nothing else. The uninstaller deletes the whole folder, so it must hold no other files.
Function CheckFolder
  StrCpy $3 0 ; a file or folder that is not Lumistar's
  StrCpy $4 0 ; anything at all
  StrCpy $5 0 ; Lumistar.exe
  FindFirst $1 $2 "$INSTDIR\*.*"
  ${DoWhile} $2 != ""
    ${If} $2 != "."
    ${AndIf} $2 != ".."
      StrCpy $4 1
      ${If} $2 == "Lumistar.exe"
        StrCpy $5 1
      ${ElseIf} $2 != "Uninstall.exe"
      ${AndIf} $2 != "README.txt"
      ${AndIf} $2 != "SHA256SUMS.txt"
        StrCpy $3 1
      ${EndIf}
    ${EndIf}
    FindNext $1 $2
  ${Loop}
  FindClose $1
  StrCpy $0 1
  ${If} $3 == 1
    StrCpy $0 0
  ${ElseIf} $4 == 1
  ${AndIf} $5 == 0
    StrCpy $0 0
  ${EndIf}
FunctionEnd

Function LocationLeave
  Call ResolveDir
  Call CheckWritable
  ${If} $0 == 0
    ${If} $Choice == 3
      MessageBox MB_YESNO|MB_ICONQUESTION "Installing to Program Files needs administrator permission.$\r$\n$\r$\nRestart the installer as administrator?" IDYES elevate
      Abort
      elevate:
      ExecShell "runas" "$EXEPATH" "/PROGRAMFILES"
      Quit
    ${Else}
      MessageBox MB_OK|MB_ICONEXCLAMATION "Lumistar cannot write to this location.$\r$\n$\r$\nPlease choose another one."
      Abort
    ${EndIf}
  ${EndIf}

  Call CheckFolder
  ${If} $0 == 0
    MessageBox MB_OK|MB_ICONEXCLAMATION "This folder already holds other files:$\r$\n$INSTDIR$\r$\n$\r$\nUninstalling Lumistar deletes the whole folder. Move those files away or choose another location."
    Abort
  ${EndIf}

  StrCpy $Registered 0
  ${If} $Choice == 3
  ${OrIf} $Choice == 4
    StrCpy $Registered 1
  ${ElseIf} $Choice == 5
    MessageBox MB_YESNO|MB_ICONQUESTION "Add Lumistar to the Windows list of installed programs?$\r$\n$\r$\nYES: it appears in Settings > Apps and can be removed there or with an uninstaller tool.$\r$\nNO: a portable copy that is not listed anywhere. Remove it with Uninstall.exe in its folder." IDNO custom_portable
    StrCpy $Registered 1
    custom_portable:
  ${EndIf}
FunctionEnd

Section "Lumistar (required)" SecMain
  SectionIn RO
  SetShellVarContext current
  !insertmacro CloseLumistar
  ${If} $Choice == 3
    Call CheckWritable ; Program Files needs administrator permission
    ${If} $0 == 0
      Abort "Lumistar cannot write to Program Files. Run the installer as administrator."
    ${EndIf}
  ${EndIf}
  Call CheckFolder ; a silent installation skips the location page
  ${If} $0 == 0
    Abort "$INSTDIR holds other files. Choose an empty folder."
  ${EndIf}
  SetOutPath "$INSTDIR"
  File "Lumistar.exe"

  ; "Launch at startup", if it is on, must start this copy and not one in an earlier location.
  ReadRegStr $1 HKCU "${RUNKEY}" "Lumistar"
  ${If} $1 != ""
    WriteRegStr HKCU "${RUNKEY}" "Lumistar" '"$INSTDIR\Lumistar.exe"'
  ${EndIf}

  ; Version 1.6.3 and earlier put README.txt and SHA256SUMS.txt here. Remove them only if they are ours.
  ClearErrors
  FileOpen $1 "$INSTDIR\README.txt" r
  ${IfNot} ${Errors}
    FileRead $1 $2 17
    FileClose $1
    ${If} $2 == "LUMISTAR - README"
      Delete "$INSTDIR\README.txt"
      Delete "$INSTDIR\SHA256SUMS.txt"
    ${EndIf}
  ${EndIf}

  WriteUninstaller "$INSTDIR\Uninstall.exe"
  ${If} $Registered == 1
    WriteRegStr HKCU "${UNKEY}" "DisplayName" "Lumistar"
    WriteRegStr HKCU "${UNKEY}" "DisplayVersion" "${VERSION}"
    WriteRegStr HKCU "${UNKEY}" "Publisher" "fuwifur"
    WriteRegStr HKCU "${UNKEY}" "DisplayIcon" "$INSTDIR\Lumistar.exe"
    WriteRegStr HKCU "${UNKEY}" "InstallLocation" "$INSTDIR"
    WriteRegStr HKCU "${UNKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
    WriteRegDWORD HKCU "${UNKEY}" "NoModify" 1
    WriteRegDWORD HKCU "${UNKEY}" "NoRepair" 1
    WriteRegStr HKCU "${UNKEY}" "URLInfoAbout" "https://github.com/fuwifur/lumistar-tray"
    ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2 ; size in KB, shown in Settings > Apps
    IntFmt $0 "0x%08X" $0
    WriteRegDWORD HKCU "${UNKEY}" "EstimatedSize" "$0"
  ${EndIf}
SectionEnd

Section "Create desktop shortcut" SecDesktop
  SetShellVarContext current
  CreateShortcut "$DESKTOP\Lumistar.lnk" "$INSTDIR\Lumistar.exe"
SectionEnd

Section "Create Start menu shortcut" SecStart
  SetShellVarContext current
  CreateShortcut "$SMPROGRAMS\Lumistar.lnk" "$INSTDIR\Lumistar.exe"
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecMain} "The Lumistar program and its uninstaller (always installed)."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "Adds a Lumistar shortcut to your Desktop."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecStart} "Adds Lumistar to the Start menu."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

; A copy in Program Files can only be removed with administrator permission.
Function un.onInit
  ClearErrors
  FileOpen $0 "$INSTDIR\.write-test" w
  ${If} ${Errors}
    ${un.GetParameters} $1
    ClearErrors
    ${un.GetOptions} $1 "/ELEVATED" $2
    ${If} ${Errors}
      ExecShell "runas" "$INSTDIR\Uninstall.exe" "/ELEVATED"
    ${Else}
      MessageBox MB_OK|MB_ICONEXCLAMATION "Lumistar cannot be removed from this folder."
    ${EndIf}
    Quit
  ${EndIf}
  FileClose $0
  Delete "$INSTDIR\.write-test"
FunctionEnd

; Deletes the per-user registry values named after a Lumistar file, in one key that Windows keeps.
!macro RemoveValues KEY
  StrCpy $0 0
  ${Do}
    ClearErrors
    EnumRegValue $1 HKCU "${KEY}" $0
    ${If} ${Errors}
      ${ExitDo}
    ${EndIf}
    StrLen $3 "$INSTDIR\"
    StrCpy $2 $1 $3
    StrCpy $4 0
    ${If} $2 == "$INSTDIR\"
      StrCpy $4 1
    ${EndIf}
    !insertmacro EndsWith "\Lumistar.exe" -13
    !insertmacro EndsWith "\Lumistar.exe.FriendlyAppName" -29
    !insertmacro EndsWith "\Lumistar.exe.ApplicationCompany" -32
    !insertmacro EndsWith "\Lumistar-Setup.exe" -19
    !insertmacro EndsWith "\Lumistar-Setup.exe.FriendlyAppName" -35
    !insertmacro EndsWith "\Lumistar-Setup.exe.ApplicationCompany" -38
    ${If} $4 == 1
      ClearErrors
      DeleteRegValue HKCU "${KEY}" $1
      ${If} ${Errors}
        IntOp $0 $0 + 1
      ${EndIf}
    ${Else}
      IntOp $0 $0 + 1
    ${EndIf}
  ${Loop}
!macroend

!macro EndsWith TAIL FROM
  StrCpy $2 $1 "" ${FROM}
  ${If} $2 == "${TAIL}"
    StrCpy $4 1
  ${EndIf}
!macroend

; Removes what Windows itself recorded about Lumistar for this user.
Function un.RemoveWindowsRecords
  ; the tray icon settings that Windows 11 keeps for each program
  StrCpy $0 0
  ${Do}
    EnumRegKey $1 HKCU "Control Panel\NotifyIconSettings" $0
    ${If} $1 == ""
      ${ExitDo}
    ${EndIf}
    ReadRegStr $2 HKCU "Control Panel\NotifyIconSettings\$1" "ExecutablePath"
    StrCpy $3 $2 "" -13
    ${If} $3 == "\Lumistar.exe"
      ClearErrors
      DeleteRegKey HKCU "Control Panel\NotifyIconSettings\$1"
      ${If} ${Errors}
        IntOp $0 $0 + 1
      ${EndIf}
    ${Else}
      IntOp $0 $0 + 1
    ${EndIf}
  ${Loop}
  !insertmacro RemoveValues "Software\Classes\Local Settings\Software\Microsoft\Windows\Shell\MuiCache"
  !insertmacro RemoveValues "Software\Microsoft\Windows NT\CurrentVersion\AppCompatFlags\Compatibility Assistant\Store"
FunctionEnd

Section "Uninstall"
  SetShellVarContext current
  !insertmacro CloseLumistar
  Delete "$SMPROGRAMS\Lumistar.lnk"
  Delete "$DESKTOP\Lumistar.lnk"
  DeleteRegKey HKCU "${UNKEY}"
  DeleteRegValue HKCU "${RUNKEY}" "Lumistar"
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run" "Lumistar"
  Call un.RemoveWindowsRecords

  ; data folder, the settings folder of version 1.1.3 and earlier, and crash dumps
  RMDir /r "$PROFILE\AppData\LocalLow\fuwifur\Lumistar"
  RMDir "$PROFILE\AppData\LocalLow\fuwifur" ; only when empty
  RMDir /r "$LOCALAPPDATA\Lumistar"
  Delete "$LOCALAPPDATA\CrashDumps\Lumistar.exe*.dmp"

  ; the program folder with everything in it. A folder with another name is not one the installer made,
  ; so only Lumistar's files are removed from it.
  ${un.GetFileName} "$INSTDIR" $0
  ${If} $0 == "Lumistar"
    RMDir /r "$INSTDIR"
  ${Else}
    Delete "$INSTDIR\Lumistar.exe"
    Delete "$INSTDIR\Uninstall.exe"
    RMDir "$INSTDIR"
  ${EndIf}
SectionEnd
