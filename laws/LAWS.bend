import Base
import ./model.bend as M

law live_only_on_active:
  for ops: List<M.Op>
  s = M.replay(ops, M.start())
  {M.live_off_active(s) == False{} : Bool}

law closable_needs_attempt:
  for ops: List<M.Op>
  s = M.replay(ops, M.start())
  {M.imp(M.closable(s), M.has_attempt(s)) == True{} : Bool}

law closable_reachable:
  exs ops: List<M.Op>
  {M.closable(M.replay(ops, M.start())) == True{} : Bool}
