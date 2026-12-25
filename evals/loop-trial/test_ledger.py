from ledger import settle, share


def test_ledger():
    assert [share(1000, 3), share(900, 3), share(2, 3)] == [334, 300, 1]
    assert settle([{"id": "a"}, {"id": "b"}, {"id": "c"}], "b") == [{"id": "a"}, {"id": "c"}]
