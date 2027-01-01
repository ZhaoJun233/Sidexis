Unicode true
RequestExecutionLevel user
ManifestSupportedOS all
ManifestDPIAware true
SetCompressor /SOLID lzma
SetDateSave off
!include MUI2.nsh
!include x64.nsh
!include WinVer.nsh

!define APPDIR "$LOCALAPPDATA\Programs\Sidexis"
!define ARP "Software\Microsoft\Windows\CurrentVersion\Uninstall\Sidexis"
!define EXE "$INSTDIR\sidexis.exe"
!define UNINSTALL "$INSTDIR\Uninstall.exe"
!define MENU "$SMPROGRAMS\Sidexis.lnk"
!define DESK "$DESKTOP\Sidexis.lnk"
!define RUNKEY "Software\Microsoft\Windows\CurrentVersion\Run"
Name "Sidexis ${VERSION}"
InstallDir "${APPDIR}"
InstallDirRegKey HKCU "${ARP}" "InstallLocation"
OutFile "${OUTPUT}"
BrandingText "Sidexis ${VERSION}  |  Windows 11 x64"
VIProductVersion ${VERSION}.0
VIAddVersionKey ProductName Sidexis
VIAddVersionKey ProductVersion ${VERSION}
VIAddVersionKey FileVersion ${VERSION}.0
VIAddVersionKey FileDescription "Sidexis 安装向导"
VIAddVersionKey LegalCopyright "Copyright (c) 2026 Sidexis"
!define MUI_ICON icon.ico
!define MUI_UNICON icon.ico
!define MUI_WELCOMEPAGE_TITLE "欢迎安装 Sidexis ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Sidexis 在桌面侧边栏显示本地 AI 会话进度。$\r$\n$\r$\n程序仅为当前用户安装，无需管理员权限。请先从系统托盘退出已运行的 Sidexis。$\r$\n$\r$\n运行需要 Microsoft Edge WebView2 Runtime。Windows 11 通常已预装，如有缺失，可在安装完成后前往微软官网下载。"
!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE CheckDirectory
!insertmacro MUI_PAGE_DIRECTORY
!define MUI_COMPONENTSPAGE_SMALLDESC
!define MUI_COMPONENTSPAGE_TEXT_TOP "按需选择附加任务。所有附加任务均可取消。"
!insertmacro MUI_PAGE_COMPONENTS
Page custom ConfirmInstall
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_TEXT "安装完成。可从安装目录运行 sidexis.exe。卸载程序时会保留个人配置。"
!define MUI_FINISHPAGE_RUN "${EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "立即启动 Sidexis"
!define MUI_FINISHPAGE_RUN_NOTCHECKED
!define MUI_FINISHPAGE_LINK "获取 Microsoft Edge WebView2 Runtime"
!define MUI_FINISHPAGE_LINK_LOCATION "https://developer.microsoft.com/microsoft-edge/webview2/"
!insertmacro MUI_PAGE_FINISH
!define MUI_UNCONFIRMPAGE_TEXT_TOP "将卸载当前用户的 Sidexis，保留个人配置和会话日志。请先从系统托盘退出 Sidexis。"
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE SimpChinese

!macro StopWith message
    MessageBox MB_OK|MB_ICONSTOP "${message}" /SD IDOK
    SetErrorLevel 2
    Abort
!macroend

!macro Init prefix callback
Function ${callback}
    SetShellVarContext current
    SetRegView 64
    System::Call 'kernel32::CreateMutexW(p0, i0, w "Local\Sidexis.Setup") p.r0 ?e'
    Pop $1
    ${If} $0 P= 0
    ${OrIf} $1 = 183
        !insertmacro StopWith "请等待其他 Sidexis 安装或卸载窗口关闭。"
    ${EndIf}
    ${IfNot} ${IsNativeAMD64}
    ${OrIfNot} ${AtLeastWin11}
        !insertmacro StopWith "此版本需要 Windows 11 x64。"
    ${EndIf}
    !if "${prefix}" == ""
        Call RestoreOptions
    !endif
FunctionEnd

; 与 0.1.0 的归属记录保持兼容，发行物完整性另用 SHA256 校验。
Function ${prefix}Fingerprint
    Pop $0
    StrCpy $5 ""
    System::Call '*(i20,i0,i0,i0,i0)p.r1'
    System::Call 'msi::MsiGetFileHashW(w r0,i0,p r1)i.r2'
    ${If} $2 = 0
        System::Call '*$1(i,i.r2,i.r3,i.r4,i.r5)'
        StrCpy $5 "$2:$3:$4:$5"
    ${EndIf}
    System::Free $1
FunctionEnd
!macroend
!insertmacro Init "" .onInit
!insertmacro Init "un." un.onInit

!macro CheckOwned prefix file key
    Push "${file}"
    Call ${prefix}Fingerprint
    ReadRegStr $6 HKCU "${ARP}" "${key}"
    ${If} $5 == ""
    ${OrIf} $5 != $6
        !insertmacro StopWith "文件缺失或无法确认归属，未进行更改。$\r$\n${file}"
    ${EndIf}
!macroend

!macro CheckLocation
    ReadRegStr $0 HKCU "${ARP}" InstallLocation
    ReadRegStr $1 HKCU "${ARP}" UninstallString
    ${If} $0 != "$INSTDIR"
    ${OrIf} $1 != '"${UNINSTALL}"'
        !insertmacro StopWith "安装记录不匹配。更换目录请先通过 Windows 设置卸载旧版。"
    ${EndIf}
!macroend

!macro CheckAvailable file
    ; 写访问能识别已映射的可执行文件，即使系统允许重命名正在运行的程序。
    System::Call 'kernel32::CreateFileW(w "${file}", i 0x40000000, i 0, p 0, i 3, i 0, p 0) p.r0'
    ${If} $0 P= -1
        !insertmacro StopWith "文件被占用或不可写，请先从系统托盘退出 Sidexis 并检查权限。$\r$\n${file}"
    ${EndIf}
    System::Call 'kernel32::CloseHandle(p r0)'
!macroend

Var OldVersion
Var OldApp
Var OldUninstaller
Var OldDesktop
Var OldMenu
Var OldRun
Var DesktopChange
Var MenuChange
Var RunChanged
Var RegistryChanged
Var AppSaved
Var UninstallerSaved
Var StagedApp
Var NewApp
Var NewUninstaller

Function CheckInstallCompatibility
    System::Call 'advapi32::RegOpenKeyExW(p 0x80000001,w "${ARP}",i0,i0x20119,*p.r0)i.r1'
    ${If} $1 = 0
        System::Call 'advapi32::RegCloseKey(p r0)'
        !insertmacro CheckLocation
        ReadRegStr $OldVersion HKCU "${ARP}" DisplayVersion
        ${If} $OldVersion != "${VERSION}"
            !insertmacro StopWith "请先通过 Windows 设置卸载旧版，再安装新版。个人配置会保留。"
        ${EndIf}
        ${If} ${FileExists} "${EXE}.sidexis-backup"
        ${OrIf} ${FileExists} "${UNINSTALL}.sidexis-backup"
            !insertmacro StopWith "检测到旧备份，请先核对安装目录中的 .sidexis-backup 文件。"
        ${EndIf}
        !insertmacro CheckAvailable "${EXE}"
        !insertmacro CheckAvailable "${UNINSTALL}"
        !insertmacro CheckOwned "" "${EXE}" AppHash
        StrCpy $OldApp $5
        !insertmacro CheckOwned "" "${UNINSTALL}" UninstallerHash
        StrCpy $OldUninstaller $5
    ${ElseIf} $1 = 2
        ${If} ${FileExists} "$INSTDIR\*.*"
            System::Call 'shlwapi::PathIsDirectoryEmptyW(w "$INSTDIR") i.r0'
            ${If} $0 = 0
                !insertmacro StopWith "首次安装请选择空目录。"
            ${EndIf}
        ${EndIf}
    ${Else}
        !insertmacro StopWith "无法检查当前用户的安装记录。"
    ${EndIf}
FunctionEnd

Function un.CheckUninstallOwnership
    !insertmacro CheckLocation
    ReadRegStr $0 HKCU "${ARP}" DisplayVersion
    ${If} $0 != "${VERSION}"
        !insertmacro StopWith "卸载器与已安装版本不一致。"
    ${EndIf}
    !insertmacro CheckOwned "un." "${EXE}" AppHash
    !insertmacro CheckOwned "un." "${UNINSTALL}" UninstallerHash
    !insertmacro CheckAvailable "${EXE}"
    !insertmacro CheckAvailable "${UNINSTALL}"
FunctionEnd

Function CheckDirectory
    ReadRegStr $0 HKCU "${ARP}" InstallLocation
    ReadRegStr $1 HKCU "${ARP}" DisplayVersion
    ${If} $0 != ""
    ${AndIf} $1 != "${VERSION}"
        MessageBox MB_OK "请先通过 Windows 设置卸载旧版，再安装新版。个人配置会保留。" /SD IDOK
        Abort
    ${EndIf}
    ${If} $0 != ""
    ${AndIf} $0 != $INSTDIR
        MessageBox MB_OK "已安装在 $0。要更换目录，请先卸载旧版，个人配置会保留。" /SD IDOK
        Abort
    ${EndIf}
FunctionEnd

Section "Sidexis 主程序" Core
    SectionIn RO
    Call CheckInstallCompatibility
    ; File 失败时 NSIS 可直接终止，故在修改旧文件之前解压。
    ClearErrors
    InitPluginsDir
    SetOutPath "$PLUGINSDIR"
    ${If} ${Errors}
        !insertmacro StopWith "无法访问临时目录。"
    ${EndIf}
    File "/oname=sidexis.exe" "${PAYLOAD}"
    ${If} ${Errors}
        !insertmacro StopWith "无法解压主程序，请检查临时目录。"
    ${EndIf}
SectionEnd
Section /o "创建桌面快捷方式" Desktop
SectionEnd
Section /o "创建开始菜单快捷方式" MenuLink
SectionEnd
Section /o "登录 Windows 时自动启动" Startup
SectionEnd

!macro RestoreLink file key section
    Push "${file}"
    Call Fingerprint
    ReadRegStr $6 HKCU "${ARP}" "${key}"
    ${If} $5 != ""
    ${AndIf} $5 == $6
        !insertmacro SelectSection ${section}
    ${EndIf}
!macroend
; 语言学等价并不保证是同一路径；比较失败时也不认领。
!macro CheckRun value
    StrCpy $R8 '${value}'
    StrCpy $R9 '"${EXE}"'
    System::Call 'kernel32::CompareStringOrdinal(w r18, i -1, w r19, i -1, i 1)i.r19'
!macroend
Function RestoreOptions
    ReadRegStr $0 HKCU "${ARP}" InstallLocation
    ${If} $0 != ""
        !insertmacro RestoreLink "${MENU}" MenuHash ${MenuLink}
        !insertmacro RestoreLink "${DESK}" DesktopHash ${Desktop}
        ReadRegStr $0 HKCU "${RUNKEY}" Sidexis
        !insertmacro CheckRun $0
        ${If} $R9 == 2
            !insertmacro SelectSection ${Startup}
        ${EndIf}
    ${EndIf}
FunctionEnd

!macro ApplyLink file key section old change
    ReadRegStr ${old} HKCU "${ARP}" "${key}"
    ClearErrors
    ${If} ${FileExists} "${file}"
        Push "${file}"
        Call Fingerprint
        ${If} $5 == ""
        ${OrIf} $5 != ${old}
            ${If} ${SectionIsSelected} ${section}
                Goto failed
            ${EndIf}
        ${ElseIfNot} ${SectionIsSelected} ${section}
            IfFileExists "${file}.sidexis-backup" failed
            Rename "${file}" "${file}.sidexis-backup"
            IfErrors failed
            StrCpy ${change} removed
            DeleteRegValue HKCU "${ARP}" "${key}"
            IfErrors failed
        ${EndIf}
    ${ElseIf} ${SectionIsSelected} ${section}
        CreateShortcut "${file}" "${EXE}"
        IfErrors failed
        StrCpy ${change} added
        Push "${file}"
        Call Fingerprint
        StrCmp $5 "" failed
        WriteRegStr HKCU "${ARP}" "${key}" $5
        IfErrors failed
    ${EndIf}
!macroend

!macro UndoLink file key old change
    ${If} ${change} == removed
        Rename "${file}.sidexis-backup" "${file}"
    ${ElseIf} ${change} == added
        Delete "${file}"
    ${EndIf}
    ${If} ${change} != ""
        ${If} ${old} != ""
            WriteRegStr HKCU "${ARP}" "${key}" ${old}
        ${Else}
            DeleteRegValue HKCU "${ARP}" "${key}"
        ${EndIf}
    ${EndIf}
!macroend

Section -Apply
    ; 只认带引号的完整路径，不修剪空白或解析裸命令。
    ClearErrors
    ReadRegStr $OldRun HKCU "${RUNKEY}" Sidexis
    ${If} ${Errors}
    ${AndIf} ${SectionIsSelected} ${Startup}
        ; 读取失败时仅允许新建不存在的登记，不覆盖不可读值。
        System::Call 'advapi32::RegGetValueW(p 0x80000001,w "${RUNKEY}",w "Sidexis",i 0xffff,p0,p0,p0)i.r0'
        ${If} $0 != 2
            !insertmacro StopWith "无法确认启动项归属，请取消自动启动选项。"
        ${EndIf}
    ${EndIf}
    !insertmacro CheckRun $OldRun
    ${If} ${SectionIsSelected} ${Startup}
    ${AndIf} $OldRun != ""
    ${AndIf} $R9 != 2
        !insertmacro StopWith "已有其他 Sidexis 启动项，请取消自动启动选项。"
    ${EndIf}
    ClearErrors
    SetOutPath "$INSTDIR"
    IfErrors failed
    ; 跨盘复制可能在磁盘满时留下部分文件，先暂存完成再动旧版。
    GetTempFileName $StagedApp "$INSTDIR"
    IfErrors failed
    System::Call 'kernel32::CopyFileW(w "$PLUGINSDIR\sidexis.exe", w "$StagedApp", i 0) i.r0'
    StrCmp $0 0 failed
    ${If} $OldVersion != ""
        Rename "${EXE}" "${EXE}.sidexis-backup"
        IfErrors failed
        StrCpy $AppSaved 1
        Rename "${UNINSTALL}" "${UNINSTALL}.sidexis-backup"
        IfErrors failed
        StrCpy $UninstallerSaved 1
    ${EndIf}
    Rename "$StagedApp" "${EXE}"
    IfErrors failed
    StrCpy $StagedApp ""
    StrCpy $NewApp 1
    StrCpy $NewUninstaller 1
    WriteUninstaller "${UNINSTALL}"
    IfErrors failed
    Push "${EXE}"
    Call Fingerprint
    StrCmp $5 "" failed
    StrCpy $7 $5
    Push "${UNINSTALL}"
    Call Fingerprint
    StrCmp $5 "" failed
    StrCpy $RegistryChanged 1
    ${If} $OldVersion == ""
        WriteRegStr HKCU "${ARP}" InstallLocation "$INSTDIR"
        WriteRegStr HKCU "${ARP}" UninstallString '"${UNINSTALL}"'
        WriteRegStr HKCU "${ARP}" DisplayName "Sidexis"
        WriteRegStr HKCU "${ARP}" DisplayIcon "${EXE}"
        WriteRegStr HKCU "${ARP}" Publisher "Sidexis"
        WriteRegDWORD HKCU "${ARP}" NoModify 1
        WriteRegDWORD HKCU "${ARP}" NoRepair 1
        IfErrors failed
    ${EndIf}
    WriteRegStr HKCU "${ARP}" AppHash $7
    WriteRegStr HKCU "${ARP}" UninstallerHash $5
    IfErrors failed
    !insertmacro ApplyLink "${DESK}" DesktopHash ${Desktop} $OldDesktop $DesktopChange
    !insertmacro ApplyLink "${MENU}" MenuHash ${MenuLink} $OldMenu $MenuChange
    ClearErrors
    ${If} ${SectionIsSelected} ${Startup}
    ${AndIf} $OldRun == ""
        WriteRegStr HKCU "${RUNKEY}" Sidexis '"${EXE}"'
        IfErrors failed
        StrCpy $RunChanged 1
    ${ElseIfNot} ${SectionIsSelected} ${Startup}
    ${AndIf} $R9 == 2
        DeleteRegValue HKCU "${RUNKEY}" Sidexis
        IfErrors failed
        StrCpy $RunChanged 1
    ${EndIf}
    WriteRegStr HKCU "${ARP}" DisplayVersion "${VERSION}"
    IfErrors failed
    ${If} $AppSaved == 1
        Delete "${EXE}.sidexis-backup"
        Delete "${UNINSTALL}.sidexis-backup"
    ${EndIf}
    ${If} $DesktopChange == removed
        Delete "${DESK}.sidexis-backup"
    ${EndIf}
    ${If} $MenuChange == removed
        Delete "${MENU}.sidexis-backup"
    ${EndIf}
    ${If} ${Errors}
        MessageBox MB_OK|MB_ICONEXCLAMATION "安装已提交，部分 .sidexis-backup 文件无法清理，请检查文件权限。" /SD IDOK
    ${EndIf}
    Goto done
failed:
    ClearErrors
    ${If} $StagedApp != ""
        Delete "$StagedApp"
    ${EndIf}
    ${If} $RunChanged == 1
        ${If} $OldRun == ""
            DeleteRegValue HKCU "${RUNKEY}" Sidexis
        ${Else}
            WriteRegStr HKCU "${RUNKEY}" Sidexis $OldRun
        ${EndIf}
    ${EndIf}
    !insertmacro UndoLink "${MENU}" MenuHash $OldMenu $MenuChange
    !insertmacro UndoLink "${DESK}" DesktopHash $OldDesktop $DesktopChange
    ${If} $RegistryChanged == 1
        ${If} $OldVersion == ""
            DeleteRegKey HKCU "${ARP}"
        ${Else}
            WriteRegStr HKCU "${ARP}" AppHash $OldApp
            WriteRegStr HKCU "${ARP}" UninstallerHash $OldUninstaller
        ${EndIf}
    ${EndIf}
    ${If} $NewUninstaller == 1
        Delete "${UNINSTALL}"
    ${EndIf}
    ${If} $NewApp == 1
        Delete "${EXE}"
    ${EndIf}
    ${If} $UninstallerSaved == 1
        Rename "${UNINSTALL}.sidexis-backup" "${UNINSTALL}"
    ${EndIf}
    ${If} $AppSaved == 1
        Rename "${EXE}.sidexis-backup" "${EXE}"
    ${EndIf}
    ${If} ${Errors}
        !insertmacro StopWith "安装失败，回滚遇到错误。请保留 .sidexis-backup 文件，检查权限与安装记录。"
    ${EndIf}
    !insertmacro StopWith "安装未完成。请从托盘退出 Sidexis，检查磁盘空间、文件归属和权限后重试。"
done:
SectionEnd

Function ConfirmInstall
    !insertmacro MUI_HEADER_TEXT "确认安装" "请核对安装位置和附加任务。"
    nsDialogs::Create 1018
    Pop $0
    ${If} $0 == error
        Abort
    ${EndIf}
    ${NSD_CreateLabel} 0 0 100% 12u "安装目录"
    Pop $0
    ${NSD_CreateText} 0 15u 100% 14u "$INSTDIR"
    Pop $0
    SendMessage $0 ${EM_SETREADONLY} 1 0
    StrCpy $1 ""
    ${If} ${SectionIsSelected} ${Desktop}
        StrCpy $1 "$1$\r$\n创建桌面快捷方式"
    ${EndIf}
    ${If} ${SectionIsSelected} ${MenuLink}
        StrCpy $1 "$1$\r$\n创建开始菜单快捷方式"
    ${EndIf}
    ${If} ${SectionIsSelected} ${Startup}
        StrCpy $1 "$1$\r$\n登录 Windows 时自动启动"
    ${EndIf}
    ${If} $1 == ""
        StrCpy $1 "无"
    ${EndIf}
    ${NSD_CreateLabel} 0 40u 100% 80u "附加任务：$1"
    Pop $0
    nsDialogs::Show
FunctionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
    !insertmacro MUI_DESCRIPTION_TEXT ${Core} "安装主程序和卸载程序。"
    !insertmacro MUI_DESCRIPTION_TEXT ${MenuLink} "在当前用户的开始菜单创建快捷方式。"
    !insertmacro MUI_DESCRIPTION_TEXT ${Startup} "当前用户登录 Windows 时启动 Sidexis。"
    !insertmacro MUI_DESCRIPTION_TEXT ${Desktop} "在当前用户的桌面创建 Sidexis 快捷方式。"
!insertmacro MUI_FUNCTION_DESCRIPTION_END

!macro RemoveShortcut file key
    Push "${file}"
    Call un.Fingerprint
    ReadRegStr $6 HKCU "${ARP}" "${key}"
    ${If} $5 != ""
    ${AndIf} $5 == $6
        Delete "${file}"
    ${EndIf}
!macroend

Section Uninstall
    Call un.CheckUninstallOwnership
    ClearErrors
    Delete "${EXE}"
    ${If} ${Errors}
        !insertmacro StopWith "无法删除程序。请从系统托盘退出 Sidexis 后重试。"
    ${EndIf}
    !insertmacro RemoveShortcut "${MENU}" MenuHash
    !insertmacro RemoveShortcut "${DESK}" DesktopHash
    ReadRegStr $0 HKCU "${RUNKEY}" Sidexis
    !insertmacro CheckRun $0
    ${If} $R9 == 2
        DeleteRegValue HKCU "${RUNKEY}" Sidexis
    ${EndIf}
    !define PROTOCOL "Software\Classes\sidexis"
    ReadRegStr $0 HKCU "${PROTOCOL}\shell\open\command" ""
    ReadRegStr $1 HKCU "${PROTOCOL}" ""
    ${If} $0 == '"${EXE}" "%1"'
    ${AndIf} $1 == "URL:Sidexis Session Protocol"
        DeleteRegValue HKCU "${PROTOCOL}\shell\open\command" ""
        DeleteRegKey /ifempty HKCU "${PROTOCOL}\shell\open\command"
        DeleteRegKey /ifempty HKCU "${PROTOCOL}\shell\open"
        DeleteRegKey /ifempty HKCU "${PROTOCOL}\shell"
        DeleteRegValue HKCU "${PROTOCOL}" "URL Protocol"
        DeleteRegValue HKCU "${PROTOCOL}" ""
        DeleteRegKey /ifempty HKCU "${PROTOCOL}"
    ${EndIf}
    ClearErrors
    Delete "${UNINSTALL}"
    ${If} ${Errors}
        !insertmacro StopWith "卸载程序仍被占用，请稍后重试。"
    ${EndIf}
    DeleteRegKey HKCU "${ARP}"
    RMDir "$INSTDIR"
SectionEnd
