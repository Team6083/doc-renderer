# Keycloak setup

doc-renderer validates bearer access tokens issued by a Keycloak realm. Its callers are
other services, which get a token for their own service account with the client
credentials grant; nobody signs in to doc-renderer. This page lists what to create in the
realm, in the order: clients, mappers, roles, token lifetimes, logout redirect.

## Clients

| Client | Type | Purpose |
| --- | --- | --- |
| `doc-renderer-api` | every login flow off, service accounts off | The value of `OIDC_AUDIENCE`, and the owner of the `render` role. |
| `<caller>` | confidential, only **Service accounts** on | One per calling service. Use the service account it already has for calling other services. |

For each caller, turn **Full scope allowed** off.

## Mappers

In the dedicated scope of each caller add an **Audience mapper**: included client audience
`doc-renderer-api`, add to access token on. doc-renderer rejects tokens whose `aud` does
not contain `OIDC_AUDIENCE` (401).

Roles are read from the access token: realm roles from `realm_access.roles` and client
roles from `resource_access.<client>.roles`. The default `roles` client scope provides
both.

## Roles

1. On `doc-renderer-api` create the client role `render`.
2. In the dedicated scope of each caller, on the Scope tab, assign `doc-renderer-api:render`
   (needed because full scope is off).
3. On the Service accounts roles tab of each caller, assign the same role.

The role gives access to every template.

## Token lifetimes

Access token lifespan: 5 minutes. Callers cache a token until 30 seconds before it expires
and drop it when they get a 401.

## Logout redirect

None: there are no user sessions.

## Service configuration

```
OIDC_ISSUER=https://<keycloak-host>/realms/<realm>
OIDC_AUDIENCE=doc-renderer-api
ALLOWED_ROLES=doc-renderer-api:render
```

See [configuration.md](configuration.md) for the full list.
