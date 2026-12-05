# zitadel-operator

A Kubernetes operator that manages the *content* of a [Zitadel](https://zitadel.com)
instance from custom resources: projects and roles, OIDC and SAML
applications, user grants, machine users with personal access tokens, the
login policy, the SMTP email provider, notification message texts, actions v1
with their flow triggers, and actions v2 targets and executions. Client ids,
client secrets, tokens and target signing keys are written straight into
Kubernetes Secrets in the namespaces where your apps read them.

It deploys nothing; it configures an existing Zitadel through its API, the way
the Terraform provider does, but from CRDs reconciled continuously.

## Kinds (`zitadel-operator.io/v1alpha1`)

| Kind | Zitadel API | Scope |
|---|---|---|
| `Project` (roles inline) | project.v2 | organization |
| `OIDCApplication` | application.v2 | project |
| `SAMLApplication` | application.v2 | project |
| `UserGrant` | authorization.v2 | organization |
| `MachineUser` (PAT, PROJECT_OWNER memberships and org roles inline) | user.v2, internal_permission.v2 | organization |
| `LoginPolicy` | management v1 | organization (singleton) |
| `EmailProvider` | admin v1 | instance |
| `MessageText` | admin v1 | instance |
| `Action` (flow triggers inline) | management v1 | organization |
| `Target` | action.v2 | instance |
| `Execution` (function conditions) | action.v2 | instance |

The v1-backed kinds are removed in Zitadel V5; each lives in its own
controller file so the swap to a v2 API is local.

## Conventions

- **Adopt by name.** The operator lists before it creates, so applying a CR
  for something that already exists takes it over instead of duplicating it.
  `EmailProvider` adopts by host and sender address.
- `status.id` holds the Zitadel id, `status.conditions[Ready]` the state.
  An execution has no id of its own: its `status.id` is the condition, for
  example `function/preuserinfo`.
- `spec.deletionPolicy: Delete|Orphan` on Project, OIDCApplication,
  SAMLApplication, UserGrant, MachineUser, Action, Target and Execution.
  Deleting an Execution empties its condition's target list. LoginPolicy,
  EmailProvider and MessageText carry no finalizer: deleting the CR never touches Zitadel.
- `spec.secretRef` writes `client-id` (always) and `client-secret` (auth
  method BASIC) for applications, and `token` for a MachineUser PAT. These
  values are only known at creation, so annotate the CR with
  `zitadel-operator.io/rotate: <any new value>` to regenerate and rewrite them.
- `spec.signingKeySecretRef` on a Target writes `signing-key`, the key
  Zitadel signs each call with (header `X-ZITADEL-Signature`). Zitadel
  returns it on every read, so the Secret is kept current; the rotate
  annotation has Zitadel generate a new one, and the old key stops at once.
- An Execution owns its condition: `spec.targetRefs` (Target CRs, same
  namespace, called in order) replaces whatever target list Zitadel held for
  it, and waits until every Target is Ready.
- `spec.clientIDRefs` on an OIDCApplication writes `client-id` alone into
  further Secrets, never `client-secret`: for a consumer in another namespace
  that only checks a token's audience.
- A SAMLApplication takes the service provider's metadata as
  `spec.metadataXml` or `spec.metadataUrl`, exactly one. Zitadel fetches a URL
  only at create or when the URL changes, so it must answer without a login
  in front, and a change behind the same URL is not picked up. The status
  carries what the service provider is given: `entityID`, `ssoURL`,
  `metadataURL` and `certificateURL`, derived from `ZITADEL_DOMAIN` and the
  same for every SAML app on the instance. A SAML app has no secret.
- CRs referencing a `Project` (by CR name, same namespace) wait until that
  Project is Ready, so roles exist before grants use them.
- Every write to Zitadel is logged as `zitadel write` with the gRPC method.
  `DRY_RUN=true` refuses every write instead; run it first against a new set
  of CRs to prove they match what is already there.

## Install

The operator authenticates as a Zitadel service user with a machine key
(JWT profile). The user needs `IAM_OWNER` for the instance-level kinds.

The repository builds the image and nothing else. It runs from
`MetsaApp/deploy` (`services/zitadel-operator`): the Deployment and its env
from the metsa-service chart, the RBAC and the CRDs as manifests beside it,
and the machine key as a `zitadel-operator-key` Secret from Infisical. CI
pushes `ghcr.io/malpou/zitadel-operator` as `sha-<sha12>` and
`main-<commit time>-<sha12>` on every merge to `main`; Flux image
automation in the deploy repo follows the `main-*` tags.

The CRDs are generated into `config/crd/` (`go generate ./...`). When one
changes, copy it into the deploy repo as
`services/zitadel-operator/production/crd-<kind>.yaml` in the same change
that needs it, before the image that relies on it rolls out. A resource the
operator starts to read or write needs its rule in that directory's
hand-written `rbac.yaml` the same way.

| Env | Meaning |
|---|---|
| `ZITADEL_DOMAIN` | public hostname of the instance |
| `ZITADEL_KEY_PATH` | path of the machine key JSON |
| `ZITADEL_ORG_ID` | organization the org-scoped kinds live in |
| `WATCH_NAMESPACE` | namespace CRs are watched in (default `zitadel-operator`) |
| `DRY_RUN` | `true` logs and refuses every write |

## Example

```yaml
apiVersion: zitadel-operator.io/v1alpha1
kind: Project
metadata: {name: grafana, namespace: zitadel-operator}
spec:
  name: grafana
  roleAssertion: true
  authorizationRequired: true
  roles:
    - {key: admin, displayName: Grafana Admin, group: grafana}
---
apiVersion: zitadel-operator.io/v1alpha1
kind: OIDCApplication
metadata: {name: grafana, namespace: zitadel-operator}
spec:
  name: grafana
  projectRef: grafana
  redirectURIs: ["https://grafana.example.com/login/generic_oauth"]
  postLogoutRedirectURIs: ["https://grafana.example.com/"]
  idTokenRoleAssertion: true
  idTokenUserinfoAssertion: true
  secretRef: {name: grafana-oidc, namespace: monitoring}
```

## Development

Go 1.27, plain controller-runtime, `controller-gen` as a Go tool, strict
`golangci-lint` (`.golangci.yml`).

```sh
go generate ./...   # deepcopy + config/crd
go build ./... && go vet ./... && go test ./...
golangci-lint run
```

`TestActionsV2AgainstZitadel` drives the Target and Execution reconcilers
against a real instance and is skipped unless `ZITADEL_TEST_PORT` (an
insecure Zitadel on localhost) and `ZITADEL_TEST_PAT` (an `IAM_OWNER`
token) are set. Run it against a throwaway instance only, for example
`ghcr.io/zitadel/zitadel` with `start-from-init --tlsMode disabled` and
`ZITADEL_FIRSTINSTANCE_PATPATH` set. Zitadel refuses a target endpoint that
does not resolve to a public address (`Errors.Target.DeniedURL`), so
private and cluster-internal URLs fail at create.

Run against a cluster and instance from your machine:

```sh
kubectl apply -f config/crd
ZITADEL_DOMAIN=auth.example.com ZITADEL_KEY_PATH=key.json ZITADEL_ORG_ID=<id> \
  go run ./cmd/zitadel-operator
```

## License

MIT, see `LICENSE`. `.golangci.yml` is based on
[maratori/golangci-lint-config](https://github.com/maratori/golangci-lint-config) (MIT).
