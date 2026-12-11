# Ingest token, v1

An ingest token is minted by the Worker (ADR 0042) and names the endpoint it may be sent to.
A reader sends it to that endpoint and to no other host, and only as `Authorization: Bearer
<token>` on `POST <endpoint>/v1/ingest`.

## Format

```
agtk_v1.<endpoint>.<key id>.<secret>.<checksum>
```

Five segments separated by `.`. No segment contains a `.`, so a token that does not split into
exactly five is malformed. The token contains no whitespace.

| Segment | Content |
|---|---|
| `agtk_v1` | The literal prefix. Any other first segment is not a v1 token. |
| `<endpoint>` | The endpoint URL's UTF-8 bytes, unpadded base64url (RFC 4648 §5). |
| `<key id>` | 1 to 64 characters of `A-Z a-z 0-9 _ -`. Opaque to a reader; the Worker looks the key up by it. |
| `<secret>` | 32 random bytes (256 bits), unpadded base64url: exactly 43 characters. |
| `<checksum>` | The first 6 characters of the lower-case, unpadded base32 (RFC 4648 §6, alphabet `a-z 2-7`) encoding of the SHA-256 of the token's text before its last `.`. |

Both base64url segments are canonical: decoding and re-encoding reproduces the segment exactly,
so `=` padding, the standard alphabet's `+` and `/`, and non-zero trailing bits are malformed.
The checksum is compared exactly; an upper-case checksum is malformed.

The checksum catches a mistyped or truncated paste before a request is made. It is not a
signature: anyone can compute it, and only the Worker can tell whether a key id and secret are
real.

## The endpoint

The decoded endpoint is an absolute URL that is the base every route is under, so a Worker
served under a path prefix carries that prefix:

- The scheme is `https`. `http` is accepted only when the host is loopback: `localhost`, an IPv4
  address in `127.0.0.0/8`, or `[::1]`.
- It has a host, and may have a port and a path.
- It has no userinfo, no query and no fragment, not even an empty `?` or `#`.
- It does not end in `/`. The routes are formed by appending `/v1/ingest`, `/v1/login/device` and
  `/v1/login/token`.

Two endpoints are the same when they are equal after lower-casing the scheme and the host. No
other normalisation applies: a path differing in case, or a default port written out, is a
different endpoint.

## Checks, in order

A reader rejects a token at the first check that fails, and the name in brackets is the
`reason` `examples/tokens.json` gives for it:

1. It splits on `.` into exactly five segments (`parts`).
2. The first segment is `agtk_v1` (`prefix`).
3. The checksum matches (`checksum`).
4. The endpoint segment is canonical unpadded base64url (`endpoint_encoding`).
5. The decoded endpoint satisfies the rules above (`endpoint`).
6. The key id satisfies its rule (`key_id`).
7. The secret is canonical unpadded base64url of exactly 32 bytes (`secret`).

Every invalid vector has exactly one fault, so a reader that checks in another order still
reaches the same reason.

## Vectors

`examples/tokens.json` holds:

- `valid`: a token with the `endpoint` it decodes to and its `key_id`.
- `invalid`: a token and the `reason` it is rejected for.
- `comparisons`: two endpoints `a` and `b`, and whether they are the `same`.
