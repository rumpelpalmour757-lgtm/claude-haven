"""Compare decision points on fixed Python modules. Runs offline, never imports the measured code."""
import ast
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
MODULES = ('v2rayn_recovery.py', 'v2rayn_watch.py', 'tun_observe.py', 'network_monitor.py',
           'haven_guard.py', 'taipei_time.py', 'wifi_observation.py')
FUNCTIONS = (ast.FunctionDef, ast.AsyncFunctionDef, ast.Lambda)
DECISIONS = (ast.If, ast.For, ast.AsyncFor, ast.While, ast.IfExp, ast.ExceptHandler, ast.match_case)


def decisions(node):
    """One per choice, loop, handler, comprehension filter or short circuit."""
    if isinstance(node, FUNCTIONS):
        return 0  # Nested functions have their own scores.
    score = int(isinstance(node, DECISIONS))
    if isinstance(node, ast.comprehension):
        score += 1 + len(node.ifs)
    if isinstance(node, ast.BoolOp):
        score += len(node.values) - 1
    return score + sum(decisions(child) for child in ast.iter_child_nodes(node))


def summarize(source):
    functions = [node for node in ast.walk(ast.parse(source)) if isinstance(node, FUNCTIONS)]
    scores = [(sum(decisions(c) for c in ast.iter_child_nodes(f)), getattr(f, 'name', '<lambda>'))
              for f in functions]
    peak, name = max(scores, default=(0, None))
    return dict(functions=len(scores), branches=sum(n for n, _ in scores), peak=peak, largest=name,
                above_20=sum(n > 20 for n, _ in scores))


def measure(ref=None):
    if ref:
        ref = subprocess.check_output(['git', 'rev-parse', '--verify', '--end-of-options',
                                       ref + '^{commit}'], cwd=ROOT, text=True).strip()
    return {name: summarize(subprocess.check_output(['git', 'show', f'{ref}:{name}'], cwd=ROOT)
                            if ref else (ROOT / name).read_bytes()) for name in MODULES}


if __name__ == '__main__':
    print(json.dumps(measure(*sys.argv[1:]), indent=2))
