import Base
import ./model.bend as M

# LAW: a live attempt only ever runs on an active task, so no task is
# done, parked or abandoned while its attempt is launching or running.
law live_only_on_active:
  for ops: List<M.Op>
  s = M.replay(ops, M.start())
  {M.live_off_active(s) == False{} : Bool}

# LAW: a task is closable only if it has had an attempt: a report the
# supervisor writes without one is never evidence.
law closable_needs_attempt:
  for ops: List<M.Op>
  s = M.replay(ops, M.start())
  {M.imp(M.closable(s), M.has_attempt(s)) == True{} : Bool}

# LAW: the model is not vacuous: some sequence makes a task closable.
law closable_reachable:
  exs ops: List<M.Op>
  {M.closable(M.replay(ops, M.start())) == True{} : Bool}
