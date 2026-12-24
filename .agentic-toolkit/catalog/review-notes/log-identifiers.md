When you judge whether logs, error messages, build artifacts or telemetry expose personal data, judge what the value reveals by itself. An opaque internal identifier (a user, account, tenant, order or request ID, a UUID, a database key) is expected there: it names nobody without access to the system that issued it, so recording one is not an exposure, and neither the ID nor its lack of redaction is a finding.

These are exposures, and stay findings at the severity their harm calls for:

- Credentials, and any value that grants access to whoever holds it, however much it looks like an ID: a session ID, a reset or invite token, an API key, a signed URL.
- Names, emails, phone numbers, postal addresses, and government or payment numbers.
- An ID that is or embeds one of these, such as an email used as the user ID.
- Free text, or a whole request, response or user object, that can carry any of these.
- An ID recorded beside a sensitive fact about the person, such as a diagnosis.
- An ID shown to a user or tenant who should not learn that it exists.

A rule the repository itself states about logging or privacy wins over this note.
