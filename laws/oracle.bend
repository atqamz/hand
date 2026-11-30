import Base
import ./model.bend as M

def pick(b: Bool, x: M.Op, y: M.Op) -> M.Op:
  match b:
    case True{}:
      x
    case False{}:
      y

def parse(+s: String) -> M.Op:
  pick(String.eq(s, "start"), M.Start{},
  pick(String.eq(s, "park"), M.Park{},
  pick(String.eq(s, "finish"), M.Finish{},
  pick(String.eq(s, "abandon"), M.Abandon{},
  pick(String.eq(s, "launch"), M.Launch{},
  pick(String.eq(s, "run"), M.Run{},
  pick(String.eq(s, "quit"), M.Quit{},
  pick(String.eq(s, "stop"), M.Quit{},
  pick(String.eq(s, "interrupt"), M.Quit{},
  pick(String.eq(s, "wdone"), M.WReport{M.Fin{}},
  pick(String.eq(s, "wprog"), M.WReport{M.Progress{}},
  pick(String.eq(s, "wstuck"), M.WReport{M.Stuck{}},
  pick(String.eq(s, "sdone"), M.SReport{M.Fin{}},
  pick(String.eq(s, "sprog"), M.SReport{M.Progress{}},
  pick(String.eq(s, "sstuck"), M.SReport{M.Stuck{}},
  pick(String.eq(s, "ackn"), M.AckNewest{},
  M.Ack{}))))))))))))))))

def parse_all(xs: List<String>) -> List<M.Op>:
  match xs:
    case Nil{}:
      Nil{}
    case Con{h, t}:
      parse(h) <> parse_all(t)

def ts(t: M.TS) -> String:
  match t:
    case M.Inbox{}:
      "inbox"
    case M.Active{}:
      "active"
    case M.Closed{}:
      "done"
    case M.Gone{}:
      "abandoned"

def b01(b: Bool) -> String:
  match b:
    case True{}:
      "1"
    case False{}:
      "0"

def show(+s: M.St) -> String:
  match s:
    case M.St{t, +a, r, w, n, o}:
      ts(t) ++ " live=" ++ b01(M.live(a)) ++ " closable=" ++ b01(M.closable(s))

def body(args: List<String>) -> String:
  match args:
    case Nil{}:
      ""
    case Con{prog, rest}:
      show(M.replay(parse_all(rest), M.start()))

def main() -> IO(Unit):
  do IO<Unit>:
    args : List<String> <- IO.args()
    IO.print(body(args))
