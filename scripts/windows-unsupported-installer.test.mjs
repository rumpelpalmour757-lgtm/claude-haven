import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const nsis = readFileSync(new URL('../packaging/windows/Cage.nsi', import.meta.url), 'utf8');
const init = nsis.match(/^Function \.onInit\s*$([\s\S]*?)^FunctionEnd\s*$/m)?.[1] ?? '';
const lines = init.split(/\r?\n/).map(line => line.trim()).filter(line => line && !line.startsWith(';'));

for (const [condition, message, reason] of [
  ['${IfNot} ${IsNativeAMD64}', 'CageSetupArch', 'unsupported_architecture'],
  ['${If} $0 < 19045', 'CageSetupWindows', 'unsupported_windows'],
]) {
  test('silent installer reports ' + reason + ' and quits before installation', () => {
    const begin = lines.indexOf(condition);
    const end = lines.indexOf('${EndIf}', begin + 1);
    const phase = lines.indexOf('!insertmacro InstallPhase "initializing"');
    assert.ok(phase >= 0 && begin > phase && end > begin && end < lines.indexOf('Call SetDefaultInstallDirectory'));
    assert.deepEqual(lines.slice(begin + 1, end), [
      'StrCpy $InstallOutcome "failed"',
      'StrCpy $HelperExit "' + reason + '"',
      'Call WriteInstallDiagnostic',
      'MessageBox MB_ICONSTOP "$(' + message + ')" /SD IDOK',
      'SetErrorLevel 1633',
      'Quit',
    ]);
  });
}
