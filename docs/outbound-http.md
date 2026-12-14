# Outbound HTTP for mail, semantic search and reCAPTCHA

The Postmark transport, the optional local semantic encoder and public form
reCAPTCHA verification use the shared bounded HTTP client. Their credentials, destinations and retry decisions remain
under Pressprout's control. The client does not make an external service
available or guarantee that a provider delivered a message.

The encoder accepts plain HTTP only to loopback, a private-network address or a
single-label container name, and any other host over HTTPS; a plain HTTP
connection that resolves outside the private network is refused. An optional
bearer key goes with every request. It checks the pinned model
digest before and after inference. Each HTTP operation has a 30-second timeout;
the complete embedding operation has a 45-second context deadline. The tags
response is limited to 512 KiB and the embedding response to 2 MiB. The request
body limit is 512 KiB. Redirects are not followed. Keyword search does not
require an encoder.

reCAPTCHA verification posts the secret and the visitor's token, never the
visitor's IP address, to Google's fixed siteverify endpoint over HTTPS on public
addresses only. One verification has a five-second deadline, connection
included, and a 16 KiB response limit; redirects are not followed and nothing
is retried. Any failure refuses the submission. Errors and logs never contain
the secret or the token. [reCAPTCHA for public forms](platform-services.md#recaptcha-for-public-forms)

Postmark sends to its fixed HTTPS endpoint using the configured server token.
Each attempt has a 20-second timeout, a 2 MiB request limit and a 16 KiB
response limit. Redirects are not followed. A known provider status is
interpreted even if its response body is too large or cannot be read. A success
without a valid receipt remains unknown; provider acceptance is not proof of
inbox delivery. A bounded response may be read until the operation deadline
before the status is classified.

The mail worker records its submission boundary before the request. If a
connection was obtained but its acknowledgement is lost, the outcome is
unknown and needs reconciliation; it is not automatically retried or sent to a
fallback. A failure before connection or a definite provider refusal follows the
existing mail retry and reconciliation rules. The HTTP client itself has no
retry loop, and its request body cannot be replayed through `GetBody`; an
underlying transport may still implement its own behavior. Review the provider
and transport contract before enabling any retry of a potentially accepted
write.

The shared client returns fixed error categories instead of raw transport
errors, URLs, credentials or response bodies. Status and response headers can
still contain provider data; callers must handle them as sensitive. A response
body limit does not limit headers: transport-level settings govern those. URL
checks are not DNS, proxy or network isolation; the caller owns transport and
dial policy, credential storage, permissions and any outbound allowlists.
