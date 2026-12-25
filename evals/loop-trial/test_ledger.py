from ledger import share


def test_ledger():
    assert share(1000, 3) * 3 >= 1000
