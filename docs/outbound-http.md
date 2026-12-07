# Outbound HTTP for mail and semantic search

The Postmark transport and the optional local semantic encoder use the shared
bounded HTTP client. Their credentials, destinations and retry decisions remain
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
