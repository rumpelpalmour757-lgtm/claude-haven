import re, json, subprocess
from pathlib import Path
p = Path('<home>/Downloads/Haven-DeepSeek-十轮独立验收提示词-20261218.txt')
text = p.read_text(encoding='utf-8', errors='replace')
line = next((l for l in text.splitlines() if l.startswith('#19')), '')
ids = re.findall(r'\b[0-9a-f]{40}\b', line)
head = subprocess.check_output(['git','-C','claude-haven','rev-parse','origin/gemini/r3-account-forms'], text=True).strip()
parent = subprocess.check_output(['git','-C','claude-haven','rev-parse','origin/gemini/r3-account-forms^'], text=True).strip()
vpath = Path('v2-ten-rounds/versions.json')
v = json.loads(vpath.read_text(encoding='utf-8'))
v['fixed_versions']['PR19'] = ids[0] if ids else head
v['version_notes'] = {
  'PR19': 'Task-file line 42 was displayed redacted; if no 40-hex was present, the actual remote head at start was recorded. The account-line agent also used a docs-only commit in its own notes; it is not a substitute for the PR head.',
  'PR13': 'Task file line 43 = 7ed593ca82b5f1ec6d1c8bbd2edf77f60e73786f; earlier 7ed593ca... is a historical snapshot from prior tasks.',
  'G_baseline': 'Task file line 41 = 8c552b1a10fd3d20bd894a5322255b8cd3133def; earlier 8c552b1... is a historical snapshot from prior tasks.'
}
v['actual_remote_heads']['gemini/r3-account-forms'] = head
v['actual_remote_heads']['gemini/r3-account-forms-parent'] = parent
v['actual_remote_heads']['private/desktop-integration'] = subprocess.check_output(['git','-C','claude-haven','rev-parse','origin/private/desktop-integration'], text=True).strip()
v['actual_remote_heads']['fix/browser-profiles-audit'] = subprocess.check_output(['git','-C','claude-haven','rev-parse','origin/fix/browser-profiles-audit'], text=True).strip()
vpath.write_text(json.dumps(v, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps({'PR19_fixed': v['fixed_versions']['PR19'], 'PR19_remote_head': head, 'PR19_parent': parent, 'PR13': v['fixed_versions']['PR13'], 'P_remote_head': v['actual_remote_heads']['fix/browser-profiles-audit']}, ensure_ascii=False, indent=2))
