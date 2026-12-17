; Preserve explicit /D and the current user's registered installation. Never
; select a machine-wide drive root just because it happens to be writable.
!macro SelectCageInstallDirectory REGISTERED
  ${If} $CageInstallDirectory != ""
    StrCpy $INSTDIR $CageInstallDirectory
  ${ElseIf} "${REGISTERED}" != ""
    StrCpy $INSTDIR "${REGISTERED}"
  ${Else}
    StrCpy $INSTDIR "$LOCALAPPDATA\Programs\NativeCage"
  ${EndIf}
!macroend
