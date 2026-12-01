# checker

A reference checker for facts a system attests ([docs/design-facts.md](../../docs/design-facts.md)): an `http.Handler` to mount at the check URL of one or more actions, configured with each action's check audience as `pgmandate action define` prints it. pgmandate asks it for the facts behind a proposal before any mandate decides; it answers with facts it signs with its own key, whose public half the action's owner sets.

Start with `checker.go`. It verifies the check (the signature with pgmandate's published keys and its own audience, the audience and tenant it is configured with, the check id, `notAfter`, `asOf`), refuses a check id it has answered, and only then calls `Facts`, the one function an adopter writes: it reads the facts from the adopter's own records, as of the time asked for if there is one.

What is only for a demonstration: the check ids answered are kept in memory, so a restart forgets them. A real checker keeps them where a restart cannot lose them for ten minutes, and reads its records with credentials that can only read.

The tests in pgmandate use it to answer checks.
