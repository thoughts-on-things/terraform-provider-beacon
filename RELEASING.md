# Releasing

Merge the release pull request that release-please keeps open. That tags the version, builds the provider for every platform, signs the checksums and publishes the GitHub release. Both registries pick new releases up from there.

## One-time setup

Releases stay off until the last step.

1. **Create a signing key.** Registries need an RSA key, and it must not change between releases.

   ```sh
   gpg --quick-generate-key "ThoughtsOnThings LLC <admin@beacon-mc.io>" rsa4096 sign never
   gpg --armor --export admin@beacon-mc.io > public.asc
   gpg --armor --export-secret-keys admin@beacon-mc.io > private.asc
   ```

2. **Save it as secrets**, then delete `private.asc` and keep a backup of the key in a password manager:

   ```sh
   gh secret set GPG_PRIVATE_KEY --repo thoughts-on-things/terraform-provider-beacon < private.asc
   gh secret set GPG_PASSPHRASE --repo thoughts-on-things/terraform-provider-beacon
   ```

3. **Let Actions open the release pull request**: [Settings → Actions → General](https://github.com/thoughts-on-things/terraform-provider-beacon/settings/actions), then "Allow GitHub Actions to create and approve pull requests".

4. **Turn releases on**, then re-run the Release workflow and merge the pull request it opens:

   ```sh
   gh variable set RELEASES_ENABLED --body true --repo thoughts-on-things/terraform-provider-beacon
   ```

5. **List the provider**, once the first release is out:
   - OpenTofu: submit the [provider](https://github.com/opentofu/registry/issues/new?template=provider.yml) as `thoughts-on-things/terraform-provider-beacon`, then the [signing key](https://github.com/opentofu/registry/issues/new?template=provider_key.yml) with `public.asc`. Your membership of the GitHub organization must be public.
   - Terraform: sign in to the [Terraform Registry](https://registry.terraform.io/publish/provider) with GitHub, add `public.asc` under your signing keys, and publish the repository.
