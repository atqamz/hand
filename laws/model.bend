import Base

type TS is Data:
  Inbox{}
  Active{}
  Closed{}
  Gone{}

type AS is Data:
  NoAtt{}
  Launching{}
  Running{}
  Ended{}

type RS is Data:
  NoRep{}
  Progress{}
  Fin{}

type St is Data:
  St{task: TS, att: AS, rep: RS, worker: Bool, unacked: Bool}

type Op is Data:
  Start{}
  Park{}
  Finish{}
  Abandon{}
  Launch{}
  Run{}
  Quit{}
  WReport{done: Bool}
  SReport{done: Bool}
  Ack{}

def start() -> St:
  St{Inbox{}, NoAtt{}, NoRep{}, False{}, False{}}

def live(a: AS) -> Bool:
  match a:
    case NoAtt{}:
      False{}
    case Launching{}:
      True{}
    case Running{}:
      True{}
    case Ended{}:
      False{}

def has_att(a: AS) -> Bool:
  match a:
    case NoAtt{}:
      False{}
    case Launching{}:
      True{}
    case Running{}:
      True{}
    case Ended{}:
      True{}

def is_active(t: TS) -> Bool:
  match t:
    case Inbox{}:
      False{}
    case Active{}:
      True{}
    case Closed{}:
      False{}
    case Gone{}:
      False{}

def is_fin(r: RS) -> Bool:
  match r:
    case NoRep{}:
      False{}
    case Progress{}:
      False{}
    case Fin{}:
      True{}

def rep_of(d: Bool) -> RS:
  match d:
    case True{}:
      Fin{}
    case False{}:
      Progress{}

def closable(s: St) -> Bool:
  match s:
    case St{t, a, r, w, u}:
      is_active(t) && is_fin(r) && w && Bool.not(live(a)) && Bool.not(u)

def step(s: St, op: Op) -> St:
  match s op:
    case St{Inbox{}, a, r, w, u} Start{}:
      St{Active{}, a, r, w, u}
    case St{Active{}, Launching{}, r, w, u} Park{}:
      St{Active{}, Launching{}, r, w, u}
    case St{Active{}, Running{}, r, w, u} Park{}:
      St{Active{}, Running{}, r, w, u}
    case St{Active{}, a, r, w, u} Park{}:
      St{Inbox{}, a, r, w, u}
    case St{Active{}, Launching{}, r, w, u} Finish{}:
      St{Active{}, Launching{}, r, w, u}
    case St{Active{}, Running{}, r, w, u} Finish{}:
      St{Active{}, Running{}, r, w, u}
    case St{Active{}, a, r, w, True{}} Finish{}:
      St{Active{}, a, r, w, True{}}
    case St{Active{}, a, r, w, False{}} Finish{}:
      St{Closed{}, a, r, w, False{}}
    case St{t, Launching{}, r, w, u} Abandon{}:
      St{t, Launching{}, r, w, u}
    case St{t, Running{}, r, w, u} Abandon{}:
      St{t, Running{}, r, w, u}
    case St{Inbox{}, a, r, w, u} Abandon{}:
      St{Gone{}, a, r, w, u}
    case St{Active{}, a, r, w, u} Abandon{}:
      St{Gone{}, a, r, w, u}
    case St{Active{}, NoAtt{}, r, w, u} Launch{}:
      St{Active{}, Launching{}, r, w, u}
    case St{Active{}, Ended{}, r, w, u} Launch{}:
      St{Active{}, Launching{}, r, w, u}
    case St{t, Launching{}, r, w, u} Run{}:
      St{t, Running{}, r, w, u}
    case St{t, Launching{}, r, w, u} Quit{}:
      St{t, Ended{}, r, w, u}
    case St{t, Running{}, r, w, u} Quit{}:
      St{t, Ended{}, r, w, u}
    case St{t, Running{}, r, w, u} WReport{d}:
      St{t, Running{}, rep_of(d), True{}, True{}}
    case St{t, a, r, w, u} SReport{d}:
      St{t, a, rep_of(d), False{}, True{}}
    case St{t, a, r, w, u} Ack{}:
      St{t, a, r, w, False{}}
    case s op:
      s

def replay(ops: List<Op>, s: St) -> St:
  match ops:
    case Nil{}:
      s
    case Con{op, rest}:
      replay(rest, step(s, op))

def imp(a: Bool, b: Bool) -> Bool:
  Bool.not(a) || b

def live_off_active(s: St) -> Bool:
  match s:
    case St{t, a, r, w, u}:
      live(a) && Bool.not(is_active(t))

def has_attempt(s: St) -> Bool:
  match s:
    case St{t, a, r, w, u}:
      has_att(a)
