"""Run with Python 3 and z3-solver. No servers or credentials are used.

The slot proof reads the Go guard. Owner proofs model one serialized operation
on disjoint, intact profile files. Filesystem behavior, crashes, simultaneity
and external identity checks are outside this model and require real tests.
"""
import ast
from pathlib import Path
import re

from z3 import (And, Array, Bool, If, Implies, Int, IntSort, Not, Or,
                Select, Solver, Store, sat, unsat)


def prove(name, fact, *assumptions):
    solver = Solver()
    solver.add(*assumptions, Not(fact))
    result = solver.check()
    if result != unsat:
        raise AssertionError((name, solver.model() if result == sat else result))
    print("proved", name)


def slot_guard(**symbols):
    # Parse the small Boolean expression, never execute source from the tree.
    source = (Path(__file__).resolve().parents[1] /
              "internal/workbench/account_environment.go").read_text(encoding="utf-8")
    match = re.search(r"func singleEnvironmentSlot\([^\n]+\) bool \{\s*return ([^\n]+)\s*\}", source)
    if not match:
        raise ValueError("slot guard changed shape, review the proof")
    expr = match[1].replace("&&", " and ").replace("||", " or ").replace("!", " not ")

    def translate(node):
        if isinstance(node, ast.Name):
            return symbols[node.id]
        if isinstance(node, ast.Constant) and type(node.value) is int:
            return node.value
        if isinstance(node, ast.UnaryOp) and isinstance(node.op, ast.Not):
            return Not(translate(node.operand))
        if isinstance(node, ast.BoolOp):
            return {ast.And: And, ast.Or: Or}[type(node.op)](*map(translate, node.values))
        if isinstance(node, ast.Compare) and len(node.ops) == 1 and isinstance(node.ops[0], ast.Eq):
            return translate(node.left) == translate(node.comparators[0])
        raise ValueError(ast.dump(node))

    return translate(ast.parse(expr.strip(), mode="eval").body)


n, cli, desktop = Int("accounts"), Bool("login"), Bool("desktop")
limit = n + If(cli, 1, 0) + If(desktop, 1, 0) <= 1
old = And(n <= 1, Implies(n == 1, Not(Or(cli, desktop))))
solver = Solver()
solver.add(n >= 0, old, Not(limit))
if solver.check() != sat:
    raise AssertionError("original double reservation was not reproduced")
print("old guard counterexample", solver.model())
guard = slot_guard(accounts=n, login=cli, desktop=desktop)
prove("one occupied or pending slot, for all nonnegative counts", guard == limit, n >= 0)

# Abstract checkEnvironmentSubject. Zero means absent. Positive numbers
# represent arbitrary, already validated subjects. The active index is a
# profile directory, never the display name or a user-selected project.
owners = Array("owners", IntSort(), IntSort())
a, b, observed, bind = Int("a"), Int("b"), Int("observed"), Bool("bind")
owner = Select(owners, a)
ok = Or(owner == 0, observed == 0, observed == owner)
after = If(And(ok, bind, observed > 0), Store(owners, a, observed), owners)
prove("first binding takes effect", Select(after, a) == observed, owner == 0, bind, observed > 0)
prove("an existing owner is invariant under a step", Select(after, a) == owner, owner > 0)
prove("no different subject admitted", Not(ok), owner > 0, observed > 0, owner != observed)
prove("another profile is unchanged", Select(after, b) == Select(owners, b), a != b)
prove("failed, empty and read-only checks never write", after == owners, Or(Not(ok), observed == 0, Not(bind)))
