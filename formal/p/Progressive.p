type Tip = (epoch: int, branch: int);
type Start = (progressive: bool, watch: int);
type Request = (attempt: int, tip: Tip, phase: int);
type Reply = (request: Request, body: int);
type Opened = (attempt: int, tip: Tip, watch: int);
type Decision = (attempt: int, tip: Tip, body: int, match: bool);

event eStart: Start;
event eSetPeer: machine;
event eRequest: Request;
event eReply: Reply;
event eTimeout: Request;
event eNewTip: Tip;
event eCancel: int;
event eTick;

event eTipObserved: Tip;
event eOpened: Opened;
event eIssued: Request;
event eConsumed: Request;
event eDecision: Decision;
event eClosed: int;

// A branch's authenticated filter is represented by one mapped value. The
// two filters share the coarse prefix and differ in the final nibble.
fun Committed(branch: int): int {
    return branch;
}

machine Client {
    var peer: machine;
    var current: Request;
    var watch: int;
    var partial: int;

    start state Running {
        entry {
            current.phase = -1;
        }

        on eSetPeer do (configuredPeer: machine) {
            peer = configuredPeer;
        }

        on eStart do (settings: Start) {
            if (current.phase == -1) {
                current.attempt = current.attempt + 1;
                watch = settings.watch;
                partial = 0;
                current.phase = 4;
                if (settings.progressive) {
                    current.phase = 0;
                }
                announce eOpened, (attempt = current.attempt, tip = current.tip, watch = watch);
                SendRequest();
            }
        }

        on eNewTip do (tip: Tip) {
            if (tip.epoch > current.tip.epoch) {
                if (current.phase != -1) {
                    Close();
                }
                current.tip = tip;
                announce eTipObserved, tip;
            }
        }

        on eCancel do (attempt: int) {
            if (current.phase != -1 && current.attempt == attempt) {
                Close();
            }
        }

        on eTimeout do (request: Request) {
            if (current.phase != -1 && current == request) {
                announce eConsumed, request;
                FailOrFallback();
            }
        }

        on eReply do (reply: Reply) {
            var assembled: int;
            if (current.phase != -1 && current == reply.request) {
                announce eConsumed, reply.request;
                if (current.phase == 4) {
                    VerifyOrFallback(reply.body);
                } else if (reply.body < 0 || reply.body > 15) {
                    FailOrFallback();
                } else {
                    assembled = partial * 16 + reply.body;
                    if (current.phase == 3) {
                        VerifyOrFallback(assembled);
                    } else {
                        partial = assembled;
                        current.phase = current.phase + 1;
                        SendRequest();
                    }
                }
            }
        }
    }

    fun SendRequest() {
        announce eIssued, current;
        send peer, eRequest, current;
    }

    fun VerifyOrFallback(body: int) {
        if (body == Committed(current.tip.branch)) {
            announce eDecision, (attempt = current.attempt, tip = current.tip,
                                 body = body, match = body == watch);
            current.phase = -1;
        } else {
            FailOrFallback();
        }
    }

    fun FailOrFallback() {
        if (current.phase == 4) {
            Close();
        } else {
            partial = 0;
            current.phase = 4;
            SendRequest();
        }
    }

    fun Close() {
        announce eClosed, current.attempt;
        current.phase = -1;
    }
}

machine Peer {
    var client: machine;
    var requests: seq[Request];

    start state Serving {
        entry (target: machine) {
            client = target;
        }

        on eRequest do (request: Request) {
            var selection: int;
            var body: int;
            var forged: Request;
            if (sizeof(requests) > 0 && $) {
                // Replay any prior request identity, across attempts, stages or tips.
                forged = requests[choose(sizeof(requests))];
                send client, eReply, (request = forged, body = Committed(forged.tip.branch));
                send client, eTimeout, forged;
            }
            if ($) {
                forged = request;
                forged.phase = (request.phase + 1) % 5;
                send client, eReply, (request = forged, body = 0);
            }
            requests += (sizeof(requests), request);

            selection = choose(4);
            if (selection == 0) {
                send client, eTimeout, request;
            } else {
                if (selection == 1) {
                    body = -1;
                } else if (selection == 2) {
                    body = 2;
                } else {
                    body = 0;
                    if (request.phase >= 3) {
                        body = Committed(request.tip.branch);
                    }
                }
                send client, eReply, (request = request, body = body);
                if ($) {
                    send client, eReply, (request = request, body = body);
                }
            }
        }
    }
}

machine Driver {
    var client: machine;
    var step: int;

    start state Active {
        entry {
            client = new Client();
            send client, eSetPeer, new Peer(client);
            send client, eStart, (progressive = true, watch = choose(3));
            send this, eTick;
        }

        on eTick do {
            step = step + 1;
            if (step == 1 && $) {
                send client, eNewTip, (epoch = 1, branch = 1);
            } else if (step == 2) {
                send client, eStart, (progressive = $, watch = choose(3));
            } else if (step == 3 && $) {
                send client, eCancel, 1;
            } else if (step == 4 && $) {
                send client, eNewTip, (epoch = 2, branch = 0);
            } else if (step == 5) {
                send client, eStart, (progressive = $, watch = choose(3));
            } else if (step == 6) {
                send client, eNewTip, (epoch = 0, branch = 1);
            }
            if (step < 6) {
                send this, eTick;
            }
        }
    }
}

spec Verification observes eTipObserved, eOpened, eIssued, eConsumed, eDecision, eClosed {
    var tip: Tip;
    var active: Opened;
    var issued: Request;
    var consumed: bool;

    start state Idle {
        on eTipObserved do (next: Tip) {
            assert next.epoch > tip.epoch, "tip epochs must increase";
            tip = next;
        }

        on eOpened goto Pending with (opened: Opened) {
            assert opened.tip == tip && opened.attempt > active.attempt, "stale attempt";
            active = opened;
            issued.phase = -1;
            consumed = false;
        }
    }

    hot state Pending {
        on eIssued do (request: Request) {
            assert request.tip == active.tip && request.attempt == active.attempt,
                "request escaped its active attempt";
            if (issued.phase != -1) {
                assert consumed, "a new request replaced an unconsumed request";
                assert request.phase > issued.phase, "request phase did not advance";
            }
            issued = request;
            consumed = false;
        }

        on eConsumed do (request: Request) {
            assert request == issued && !consumed, "stale or duplicate request processed";
            consumed = true;
        }

        on eDecision goto Idle with (decision: Decision) {
            assert consumed && issued.phase >= 3, "decision without a complete reply";
            assert decision.tip == tip && decision.attempt == active.attempt,
                "decision escaped its active attempt";
            assert decision.body == Committed(tip.branch), "unauthenticated decision";
            assert decision.match == (active.watch == Committed(tip.branch)),
                "decision used an inconsistent watch or filter";
        }

        on eClosed goto Idle with (attempt: int) {
            assert attempt == active.attempt, "closed the wrong attempt";
        }
    }
}

test tcProgressive [main = Driver]:
    assert Verification in {Driver, Client, Peer};
