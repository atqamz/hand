import io
import itertools
import os
import contextlib

TS = ["Inbox{}", "Active{}", "Closed{}", "Gone{}"]
AS = ["NoAtt{}", "Launching{}", "Running{}", "Ended{}"]
RS = ["NoRep{}", "Progress{}", "Fin{}", "Stuck{}"]
B = ["True{}", "False{}"]
OPS = ["Start{}", "Park{}", "Finish{}", "Abandon{}", "Launch{}", "Run{}", "Quit{}", "WReport{d}", "SReport{d}", "Ack{}", "AckNewest{}"]


def m(c):
    return c if c in B else "M." + c


def cases():
    print("def step_ok(op: M.Op, s: M.St) -> T(M.imp(good(s), good(M.step(s, op)))):")
    print("  match op s:")
    for o, t, a, w, n, k in itertools.product(OPS, TS, AS, B, B, B):
        print(f"    case {m(o)} M.St{{{m(t)}, {m(a)}, r, {w}, {n}, {k}}}:")
        print("      Unit{}")
    print()
    print("def point_ok(s: M.St) -> T(M.imp(good(s), Bool.not(M.live_off_active(s)) && M.imp(M.closable(s), M.has_attempt(s)))):")
    print("  match s:")
    for t, a, r, w, n, k in itertools.product(TS, AS, RS, B, B, B):
        print(f"    case M.St{{{m(t)}, {m(a)}, {m(r)}, {w}, {n}, {k}}}:")
        print("      Unit{}")
    print()


path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "PROOF.bend")
src = open(path).read()
a = src.index("def step_ok(")
b = src.index("def sym(")
buf = io.StringIO()
with contextlib.redirect_stdout(buf):
    cases()
open(path, "w").write(src[:a] + buf.getvalue() + src[b:])
