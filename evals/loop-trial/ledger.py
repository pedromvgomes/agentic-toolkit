"""Splits a bill and prints the bills still open once it is settled."""

import json


def share(total_cents: int, people: int) -> int:
    """What each person pays, in cents, rounded up so the shares cover the total."""
    return -(-total_cents // people)


def settle(bills: list[dict], bill_id: str) -> list[dict]:
    """The bills other than bill_id."""
    return [b for b in bills if b["id"] != bill_id]


def main(argv: list[str]) -> None:
    path, bill_id = argv
    with open(path) as f:
        bills = json.load(f)
    print(json.dumps(settle(bills, bill_id)))


if __name__ == "__main__":
    import sys

    main(sys.argv[1:])
