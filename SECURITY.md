# Security policy

## Supported versions

Only the latest release gets security fixes. Upgrade before reporting an
issue against an older version.

## Reporting a vulnerability

Please report privately through GitHub's private vulnerability reporting:
open the repository's **Security** tab and choose **Report a vulnerability**
(<https://github.com/antavik/dash-cli/security/advisories/new>). Do not open a
public issue for a security problem.

Expect an acknowledgement within 7 days. Once the issue is confirmed, a fix is
released and the advisory is published, with credit unless you prefer
otherwise.

## Scope

- dash-cli talks only to the Dash app's local API on the loopback interface
  (`-api-url` and `DASH_API_URL` accept loopback addresses only); it makes no
  other network requests. A way to make it reach anything else is in scope.
- Docset content is third-party: it comes from the docsets installed in Dash.
  Problems in that content itself belong with the docset's publisher, but ways
  it can make dash-cli misbehave (for example through the MCP server) are in
  scope.
- Vulnerabilities in Dash itself should go to Kapeli, the maker of Dash.

## Verifying a release

Each release ships `checksums.txt` and a signed build provenance attestation
for every archive. To check an archive you downloaded:

```sh
# The archive was built by this repository's release workflow.
gh attestation verify dash-cli_<version>_<os>_<arch>.tar.gz --repo antavik/dash-cli

# The archive matches the published checksum.
sha256sum --check --ignore-missing checksums.txt   # macOS: shasum -a 256 -c --ignore-missing checksums.txt
```
