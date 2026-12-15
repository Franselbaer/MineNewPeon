# Signed releases

A checksum in the same release only protects against damaged downloads. To make a manipulated release noticeable as well, the
pipeline signs the file `SHA256SUMS` of every release with Ed25519 and adds `SHA256SUMS.sig`. The daemon checks the signature
with fixed, built-in public keys (`internal/verify/keys.txt`) and then the checksum of the package. The update package has its
own list `SHA256SUMS-alpine-<arch>` with a signature next to it.

State: prepared, not enforced yet. As long as `keys.txt` is empty the pipeline does not sign (a note appears in the run) and
`verify.Enforced()` is `false`. The signature check in the updater is only required once keys are entered. The device no longer
installs miner packages of its own (the miner comes with the system image), so the key of the `bfgminer` repository only
protects the release of the fork itself, not a download on the device.

## Setup (once, by the maintainer)

Two separate keys, so that a loss only affects one repository: one for `MineNewPeon`, one for `bfgminer`.
The private keys never appear in chat, logs or the repository.

1. Generate the key (OpenSSL 3, available on macOS), here for MineNewPeon:

   ```
   cd "$(mktemp -d)"
   openssl genpkey -algorithm ed25519 -out mnp-release.pem
   openssl pkey -in mnp-release.pem -pubout -outform DER | tail -c 32 | base64
   ```

   The last line is the public key (44 characters, base64). Do the same for the fork with `bfgminer-release.pem`.

2. Store the private key in the password manager (content of `*.pem`). Without a backup it is gone when lost, and all devices
   would need a new image.

3. Store the private key as a secret in the respective repository (it reads from the file, nothing appears in the terminal):

   ```
   gh secret set RELEASE_SIGNING_KEY -R Franselbaer/MineNewPeon < mnp-release.pem
   gh secret set RELEASE_SIGNING_KEY -R Franselbaer/bfgminer < bfgminer-release.pem
   ```

4. Delete the local `.pem` files: `rm mnp-release.pem bfgminer-release.pem`.

5. Add the two public keys (one line each) to `internal/verify/keys.txt` with a comment before them, through a pull request.
   From then on `Enforced()` is true. Rotation: add the new public key as well, sign image and release with the new one, remove
   the old one only after a transition period.

6. Recommended, in GitHub under Settings, Environments: create an environment `release` with "Required reviewers" (you), move
   the secret there and add `environment: release` to the release workflows. Then only an approved tag run can sign.

## Check a signature by hand

```
openssl pkey -pubin -inform DER -in <(printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; echo '<PUBLIC-KEY-BASE64>' | base64 -d) -out pub.pem
openssl pkeyutl -verify -rawin -pubin -inkey pub.pem -in SHA256SUMS -sigfile SHA256SUMS.sig
sha256sum -c SHA256SUMS --ignore-missing
```

## Format

- `SHA256SUMS`: output of `sha256sum`, one line per file.
- `SHA256SUMS.sig`: raw 64-byte Ed25519 signature over the file content (`openssl pkeyutl -sign -rawin`). It is also accepted as base64 text.
- `keys.txt`: one public key (32 bytes, base64) per line.

## Still open

- The system update calls `verify.VerifySums` and `verify.CheckFile` before it writes anything.
- Image build: sign the `SHA256SUMS` of the images and build the public key into the image.
- Additionally GitHub artifact attestations as proof of origin (`gh attestation verify`), only as a bonus for humans.
