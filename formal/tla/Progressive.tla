---------------------------- MODULE Progressive ----------------------------
EXTENDS Naturals, Sequences

CONSTANTS MaxAttempt, MaxEpoch, PermitEarlyNegative, IgnoreRequestIdentity

(* The two branches commit to different full mapped values with the same
   coarse prefix. The values below use a four-component representation.
   Equality with Committed abstracts re-encoding and the trusted hash check. *)
Branches == {"a", "b"}
Stages == 1..4
Ready == 0
Basic == 5
Malformed == 2
Absent == <<>>
Committed == [a |-> <<0, 0, 0, 0>>, b |-> <<0, 0, 0, 1>>]
Watches == {Committed.a, Committed.b, <<1, 0, 0, 0>>}
FullBodies == {Committed.a, Committed.b, <<1, 0, 0, 0>>, <<Malformed, 0, 0, 0>>}
PartialBodies == {0, 1, Malformed}

(* --algorithm Progressive
variables attempt = 0, epoch = 0, branch = "a", watch = Committed.a,
          phase = Ready, parts = <<>>, result = "idle", verified = Absent,
          processedBoundReply = TRUE;

define
  Pending == phase /= Ready
  TypeOK ==
    /\ attempt \in 0..MaxAttempt
    /\ epoch \in 0..MaxEpoch
    /\ branch \in Branches
    /\ watch \in Watches
    /\ phase \in Stages \cup {Ready, Basic}
    /\ parts \in UNION {[1..n -> {0, 1}] : n \in 0..3}
    /\ result \in {"idle", "pending", "match", "negative", "failed", "cancelled"}
    /\ Pending = (result = "pending")
    /\ IF phase \in Stages THEN Len(parts) = phase - 1 ELSE parts = <<>>
  OnlyBoundRepliesProcessed == processedBoundReply
  OnlyAuthenticatedDecisions ==
    IF result \in {"match", "negative"}
    THEN /\ verified = Committed[branch]
         /\ (result = "match") = (watch = Committed[branch])
    ELSE verified = Absent
  PendingTerminates == Pending ~> (phase = Ready)

  Bound(req) ==
    /\ req.attempt = attempt
    /\ req.epoch = epoch
    /\ req.branch = branch
    /\ req.phase = phase

  HonestBody ==
    IF phase = Basic THEN Committed[branch] ELSE Committed[branch][phase]

  AdversaryRequests ==
    [attempt : 0..attempt, epoch : 0..epoch,
     branch : Branches, phase : Stages \cup {Basic}]
end define;

macro finish(body) begin
  verified := body;
  result := IF watch = body THEN "match" ELSE "negative";
  phase := Ready;
  parts := <<>>;
end macro;

macro fallback() begin
  phase := Basic;
  parts := <<>>;
end macro;

macro fail(reason) begin
  phase := Ready;
  parts := <<>>;
  verified := Absent;
  result := reason;
end macro;

macro receive(req, body) begin
  if Bound(req) \/ IgnoreRequestIdentity then
    processedBoundReply := Bound(req);
    if phase = Basic then
      if body = Committed[branch] then
        finish(body);
      else
        fail("failed");
      end if;
    elsif body = Malformed then
      fallback();
    elsif PermitEarlyNegative /\ phase = 1 /\ body /= watch[1] then
      finish(<<body>>);
    elsif phase = 4 then
      if Append(parts, body) = Committed[branch] then
        finish(Append(parts, body));
      else
        fallback();
      end if;
    else
      parts := Append(parts, body);
      phase := phase + 1;
    end if;
  end if;
end macro;

fair process Honest = "honest"
begin
HonestDeliver:
  while TRUE do
    await Pending;
    with req = [attempt |-> attempt, epoch |-> epoch,
                branch |-> branch, phase |-> phase] do
      receive(req, HonestBody);
    end with;
  end while;
end process;

process Adversary = "adversary"
begin
AdversaryDeliver:
  while TRUE do
    await Pending;
    with req \in AdversaryRequests,
         body \in IF phase = Basic THEN FullBodies ELSE PartialBodies do
      receive(req, body);
    end with;
  end while;
end process;

process Caller = "caller"
begin
CallerEvent:
  while TRUE do
    either
      await phase = Ready /\ attempt < MaxAttempt;
      with selectedWatch \in Watches, start \in {1, Basic} do
        watch := selectedWatch;
        phase := start;
        attempt := attempt + 1;
        verified := Absent;
        result := "pending";
        processedBoundReply := TRUE;
      end with;
    or
      await epoch < MaxEpoch;
      branch := IF branch = "a" THEN "b" ELSE "a";
      epoch := epoch + 1;
      fail("cancelled");
    or
      await Pending;
      fail("cancelled");
    or
      await Pending;
      if phase = Basic then
        fail("failed");
      else
        fallback();
      end if;
    end either;
  end while;
end process;
end algorithm; *)

\* BEGIN TRANSLATION
\* END TRANSLATION

\* The liveness negative control runs the same transitions without honest-delivery fairness.
UnfairSpec == Init /\ [][Next]_vars

=============================================================================
