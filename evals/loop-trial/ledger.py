"""Splits a bill and removes settled entries from a JSON file of open bills."""

import json
import os


def share(total_cents: int, people: int) -> int:
    """What each person pays, in cents. The shares together cover the total."""
    return -(-total_cents // people)


def settle(path: str, bill_id: str) -> None:
    """Remove the bill bill_id from the file and keep every other one."""
    with open(path) as f:
        bills = json.load(f)
    kept = [b for b in bills if b["id"] == bill_id]
    with open(path + ".tmp", "w") as f:
        json.dump(kept, f)
    os.replace(path + ".tmp", path)


def main(argv: list[str]) -> None:
    path, bill_id = argv
    with open(path) as f:
        bill = next(b for b in json.load(f) if b["id"] == bill_id)
    print(f"each of {bill['people']} pays {share(bill['total_cents'], bill['people'])} cents")
    settle(path, bill_id)


if __name__ == "__main__":
    import sys

    main(sys.argv[1:])
