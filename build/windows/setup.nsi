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
Name "Sidexis 0.1.0"
InstallDir "${APPDIR}"
InstallDirRegKey HKCU "${ARP}" "InstallLocation"
!define RUNKEY "Software\Microsoft\Windows\CurrentVersion\Run"
OutFile "${OUTPUT}"
BrandingText "Sidexis 0.1.0  |  Windows 11 x64"
VIProductVersion 0.1.0.0
VIAddVersionKey ProductName Sidexis
VIAddVersionKey ProductVersion 0.1.0
VIAddVersionKey FileVersion 0.1.0.0
VIAddVersionKey FileDescription "Sidexis 安装向导"
VIAddVersionKey LegalCopyright "Copyright (c) 2026 Sidexis"
!define MUI_ICON icon.ico
!define MUI_UNICON icon.ico
!define MUI_WELCOMEPAGE_TITLE "欢迎安装 Sidexis 0.1.0"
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
    !if "${prefix}" == ""
        Call RestoreOptions
    !endif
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
FunctionEnd

; 用系统文件指纹辨认本次安装创建的文件，避免覆盖或删除用户后来替换的同名文件。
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
    ${If} ${FileExists} "${file}"
        Push "${file}"
        Call ${prefix}Fingerprint
        ReadRegStr $6 HKCU "${ARP}" "${key}"
        ${If} $5 == ""
        ${OrIf} $5 != $6
            !insertmacro StopWith "无法确认文件归属，请先将它移到其他位置。$\r$\n${file}"
        ${EndIf}
    ${EndIf}
!macroend

!macro Remember file key
    Push "${file}"
    Call Fingerprint
    ${If} $5 == ""
        !insertmacro StopWith "无法读取文件，请检查磁盘空间和权限。$\r$\n${file}"
    ${EndIf}
    WriteRegStr HKCU "${ARP}" "${key}" $5
!macroend

!macro CheckRegistration
    ReadRegStr $0 HKCU "${ARP}" InstallLocation
    ReadRegStr $1 HKCU "${ARP}" UninstallString
    ReadRegStr $2 HKCU "${ARP}" DisplayVersion
    ${If} $0 != "$INSTDIR"
    ${OrIf} $1 != '"${UNINSTALL}"'
    ${OrIf} $2 != "0.1.0"
        !insertmacro StopWith "检测到其他安装记录。请先通过 Windows 设置卸载相应版本。"
    ${EndIf}
!macroend

Function CheckDirectory
    ReadRegStr $0 HKCU "${ARP}" InstallLocation
    ${If} $0 != ""
    ${AndIf} $0 != $INSTDIR
        MessageBox MB_OK "已安装在 $0。要更换目录，请先卸载旧版，个人配置会保留。" /SD IDOK
        Abort
    ${EndIf}
FunctionEnd

Section "Sidexis 主程序" Core
    SectionIn RO
    System::Call 'advapi32::RegOpenKeyExW(p 0x80000001,w "${ARP}",i0,i0x20119,*p.r0)i.r1'
    ${If} $1 = 0
        System::Call 'advapi32::RegCloseKey(p r0)'
        !insertmacro CheckRegistration
    ${ElseIf} $1 != 2
        !insertmacro StopWith "无法检查当前用户的安装记录。"
    ${EndIf}
    !insertmacro CheckOwned "" "${EXE}" AppHash
    !insertmacro CheckOwned "" "${UNINSTALL}" UninstallerHash
    Call CheckOptions
    ${If} ${SectionIsSelected} 1
        !insertmacro CheckOwned "" "${DESK}" DesktopHash
    ${EndIf}
    ClearErrors
    SetOutPath "$INSTDIR"
    WriteRegStr HKCU "${ARP}" InstallLocation "$INSTDIR"
    WriteRegStr HKCU "${ARP}" UninstallString '"${UNINSTALL}"'
    WriteRegStr HKCU "${ARP}" DisplayVersion "0.1.0"
    IfErrors failed
    ${IfNot} ${FileExists} "${UNINSTALL}"
        WriteUninstaller "${UNINSTALL}"
        IfErrors failed
        !insertmacro Remember "${UNINSTALL}" UninstallerHash
    ${EndIf}
    WriteRegStr HKCU "${ARP}" DisplayName "Sidexis"
    WriteRegStr HKCU "${ARP}" DisplayIcon "${EXE}"
    WriteRegStr HKCU "${ARP}" Publisher "Sidexis"
    WriteRegDWORD HKCU "${ARP}" NoModify 1
    WriteRegDWORD HKCU "${ARP}" NoRepair 1
    IfErrors failed
    ; 同版本重装也要更新前面已核对归属的主程序。
    SetOverwrite on
    File "/oname=sidexis.exe" "${PAYLOAD}"
    IfErrors failed
    !insertmacro Remember "${EXE}" AppHash
    IfErrors failed
    Goto done
    failed:
        !insertmacro StopWith "安装未完成。请检查磁盘空间和写入权限后重试。"
    done:
SectionEnd

Section /o "创建桌面快捷方式" Desktop
    ${IfNot} ${FileExists} "${DESK}"
        ClearErrors
        CreateShortcut "${DESK}" "${EXE}"
        ${If} ${Errors}
            !insertmacro StopWith "未能创建桌面快捷方式。"
        ${EndIf}
        !insertmacro Remember "${DESK}" DesktopHash
    ${EndIf}
SectionEnd

Section /o "创建开始菜单快捷方式" MenuLink
    ${IfNot} ${FileExists} "${MENU}"
        ClearErrors
        CreateShortcut "${MENU}" "${EXE}"
        ${If} ${Errors}
            !insertmacro StopWith "无法创建开始菜单快捷方式。"
        ${EndIf}
        !insertmacro Remember "${MENU}" MenuHash
    ${EndIf}
SectionEnd

Section /o "登录 Windows 时自动启动" Startup
    ClearErrors
    WriteRegStr HKCU "${RUNKEY}" Sidexis '"${EXE}"'
    ${If} ${Errors}
        !insertmacro StopWith "未能设置自动启动。"
    ${EndIf}
SectionEnd

Function CheckOptions
    ${If} ${SectionIsSelected} ${MenuLink}
        !insertmacro CheckOwned "" "${MENU}" MenuHash
    ${EndIf}
    ${If} ${SectionIsSelected} ${Startup}
        ReadRegStr $0 HKCU "${RUNKEY}" Sidexis
        ${If} $0 != ""
        ${AndIf} $0 != '"${EXE}"'
            !insertmacro StopWith "已有其他 Sidexis 启动项，请取消自动启动选项。"
        ${EndIf}
    ${EndIf}
FunctionEnd

!macro OwnedLink file key section restore
    Push "${file}"
    Call Fingerprint
    ReadRegStr $6 HKCU "${ARP}" "${key}"
    ${If} $5 != ""
    ${AndIf} $5 == $6
        !if ${restore} == 1
            !insertmacro SelectSection ${section}
        !else
            ${IfNot} ${SectionIsSelected} ${section}
                ClearErrors
                Delete "${file}"
                ${If} ${Errors}
                    !insertmacro StopWith "未能删除快捷方式：${file}"
                ${EndIf}
                DeleteRegValue HKCU "${ARP}" "${key}"
            ${EndIf}
        !endif
    ${EndIf}
!macroend

Function RestoreOptions
    ReadRegStr $0 HKCU "${ARP}" InstallLocation
    ${If} $0 != ""
        !insertmacro OwnedLink "${MENU}" MenuHash ${MenuLink} 1
        !insertmacro OwnedLink "${DESK}" DesktopHash ${Desktop} 1
        ReadRegStr $0 HKCU "${RUNKEY}" Sidexis
        ${If} $0 == '"${EXE}"'
            !insertmacro SelectSection ${Startup}
        ${EndIf}
    ${EndIf}
FunctionEnd

Section -Reconcile
    !insertmacro OwnedLink "${MENU}" MenuHash ${MenuLink} 0
    !insertmacro OwnedLink "${DESK}" DesktopHash ${Desktop} 0
    ${IfNot} ${SectionIsSelected} ${Startup}
        ReadRegStr $0 HKCU "${RUNKEY}" Sidexis
        ${If} $0 == '"${EXE}"'
            DeleteRegValue HKCU "${RUNKEY}" Sidexis
        ${EndIf}
    ${EndIf}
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
    !insertmacro CheckRegistration
    !insertmacro CheckOwned "un." "${EXE}" AppHash
    !insertmacro CheckOwned "un." "${UNINSTALL}" UninstallerHash
    ClearErrors
    Delete "${EXE}"
    ${If} ${Errors}
        !insertmacro StopWith "无法删除程序。请从系统托盘退出 Sidexis 后重试。"
    ${EndIf}
    !insertmacro RemoveShortcut "${MENU}" MenuHash
    !insertmacro RemoveShortcut "${DESK}" DesktopHash
    ReadRegStr $0 HKCU "Software\Microsoft\Windows\CurrentVersion\Run" Sidexis
    ${If} $0 == '"${EXE}"'
        DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" Sidexis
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
