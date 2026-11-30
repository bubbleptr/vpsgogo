# Releasing VPSGoGo

A release is a macOS disk image and a signed update on GitHub Releases. Installed apps check the latest release, and install it only if the update archive's signature matches the public key in `apps/desktop/mygo.json`.

## Once, on the Mac that releases

- **Developer ID.** `security find-identity -v -p codesigning` lists a "Developer ID Application" identity.
- **Notarization.** `mygo.json` names the notarytool keychain profile `voily-notary`, which belongs to the developer team, not to one app. Check that it works:

  ```sh
  xcrun notarytool history --keychain-profile voily-notary
  ```

  On a Mac without it, create it with `xcrun notarytool store-credentials voily-notary`, or name another working profile in `mygo.json`.

- **The update key.** `go tool mygo keygen` wrote it to `~/Library/Application Support/mygo/update-keys/mygo-update.key`. Back it up in a password manager. Installed apps accept only updates signed with it: losing it strands every installed app on its version, and anyone who has it can ship code to every user. Never commit it, and never print it.

## Each release

1. Set the version in `apps/desktop/mygo.json`, and add its section to `CHANGELOG.md` under `## <version>`. The section is the update window's release notes.
2. Check the build:

   ```sh
   scripts/verify.sh M8
   ```

3. Build, sign, notarize and upload to a draft release `v<version>`:

   ```sh
   VERSION=<version> scripts/build-agent.sh
   cd apps/desktop
   MYGO_UPDATER_PRIVATE_KEY="$(<"$HOME/Library/Application Support/mygo/update-keys/mygo-update.key")" \
     go tool mygo build -platform darwin/universal -sign "Developer ID Application: <name> (<team>)" -upload
   ```

   Build the agent with the app's version first: the app embeds it, and a VPS reports it.
4. Open the draft on GitHub, check the disk image on a Mac that never ran VPSGoGo, and publish it. Publishing makes it the latest release, which installed apps check.

## What an update does not do

An update replaces the app. The `gogo-agent` already on servers stays as it is until VPSGoGo provisions or installs monitoring on that server again.
