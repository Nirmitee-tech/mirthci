# Security policy

## Report a problem

Do not open a public issue for a security problem. Use GitHub private vulnerability reporting: on the repository page, open **Security**, then **Report a vulnerability**.

Include the version (`mirthci version`), the engine version, the steps to reproduce, and the result you expected. Do not include real patient data, passwords or a real configuration map.

We reply within 5 working days.

## Scope

MirthCI runs in your own environment and sends no usage data. It talks only to the engine that you name.

Plan files and the files in `.mirthci/` hold engine configuration, which can include passwords for other systems. Treat them like an engine backup. The README section "Security" has the details.

## Supported versions

Security fixes go into the latest release.

## Check a download

Each release has a `checksums.txt` file, a signature made with cosign (keyless), and a build attestation.

```sh
sha256sum --check --ignore-missing checksums.txt
gh attestation verify mirthci_*_linux_amd64.tar.gz --repo Nirmitee-tech/mirthci
```
