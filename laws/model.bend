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
  Stuck{}

type St is Data:
  St{task: TS, att: AS, rep: RS, worker: Bool, newest_unread: Bool, older_unread: Bool}

type Op is Data:
  Start{}
  Park{}
  Finish{}
  Abandon{}
  Launch{}
  Run{}
  Quit{}
  WReport{status: RS}
  SReport{status: RS}
  Ack{}
  AckNewest{}

def start() -> St:
  St{Inbox{}, NoAtt{}, NoRep{}, False{}, False{}, False{}}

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
    case Stuck{}:
      False{}

def closable(s: St) -> Bool:
  match s:
    case St{t, a, r, w, n, o}:
      is_active(t) && is_fin(r) && w && Bool.not(live(a)) && Bool.not(n) && Bool.not(o)

def step(s: St, op: Op) -> St:
  match s op:
    case St{Inbox{}, a, r, w, n, o} Start{}:
      St{Active{}, a, r, w, n, o}
    case St{Active{}, Launching{}, r, w, n, o} Park{}:
      St{Active{}, Launching{}, r, w, n, o}
    case St{Active{}, Running{}, r, w, n, o} Park{}:
      St{Active{}, Running{}, r, w, n, o}
    case St{Active{}, a, r, w, n, o} Park{}:
      St{Inbox{}, a, r, w, n, o}
    case St{Active{}, Launching{}, r, w, n, o} Finish{}:
      St{Active{}, Launching{}, r, w, n, o}
    case St{Active{}, Running{}, r, w, n, o} Finish{}:
      St{Active{}, Running{}, r, w, n, o}
    case St{Active{}, a, r, w, True{}, o} Finish{}:
      St{Active{}, a, r, w, True{}, o}
    case St{Active{}, a, r, w, False{}, True{}} Finish{}:
      St{Active{}, a, r, w, False{}, True{}}
    case St{Active{}, a, r, w, False{}, False{}} Finish{}:
      St{Closed{}, a, r, w, False{}, False{}}
    case St{t, Launching{}, r, w, n, o} Abandon{}:
      St{t, Launching{}, r, w, n, o}
    case St{t, Running{}, r, w, n, o} Abandon{}:
      St{t, Running{}, r, w, n, o}
    case St{Inbox{}, a, r, w, n, o} Abandon{}:
      St{Gone{}, a, r, w, n, o}
    case St{Active{}, a, r, w, n, o} Abandon{}:
      St{Gone{}, a, r, w, n, o}
    case St{Active{}, NoAtt{}, r, w, n, o} Launch{}:
      St{Active{}, Launching{}, r, w, n, o}
    case St{Active{}, Ended{}, r, w, n, o} Launch{}:
      St{Active{}, Launching{}, r, w, n, o}
    case St{t, Launching{}, r, w, n, o} Run{}:
      St{t, Running{}, r, w, n, o}
    case St{t, Launching{}, r, w, n, o} Quit{}:
      St{t, Ended{}, r, w, n, o}
    case St{t, Running{}, r, w, n, o} Quit{}:
      St{t, Ended{}, r, w, n, o}
    case St{t, Running{}, r, w, n, o} WReport{d}:
      St{t, Running{}, d, True{}, True{}, n || o}
    case St{t, NoAtt{}, r, w, n, o} SReport{d}:
      St{t, NoAtt{}, r, w, True{}, n || o}
    case St{t, a, r, w, n, o} Ack{}:
      St{t, a, r, w, False{}, False{}}
    case St{t, a, r, w, n, o} AckNewest{}:
      St{t, a, r, w, False{}, o}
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
    case St{t, a, r, w, n, o}:
      live(a) && Bool.not(is_active(t))

def has_attempt(s: St) -> Bool:
  match s:
    case St{t, a, r, w, n, o}:
      has_att(a)
