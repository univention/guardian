<!--
Copyright (C) 2023-2026 Univention GmbH

SPDX-License-Identifier: AGPL-3.0-only
-->

[![Renovate](https://img.shields.io/badge/renovate-enabled-brightgreen.svg)](../issues/?search=Dependency%20Dashboard)
[![Renovate](https://img.shields.io/badge/renovate-pipeline-brightgreen.svg)](../pipelines/new?var[RUN_RENOVATE]=yes)

# Developing Guardian

This file covers building, testing and releasing the
`univention-guardian-server` package. It relies on Univention's internal build
and release infrastructure. For what the package is and how to operate it, see
the [root README](README.md); for design decisions see
[`docs/architecture.md`](docs/architecture.md).

## Branch builds

Every branch or MR build publishes the `.deb` to a per-branch Aptly repo
(`debian-aptly`). Install it on a UCS server to test your branch. Replace
`<branch>` with your branch.

```sh
echo "deb [trusted=yes] http://omar.knut.univention.de/build2/git/guardian <branch> main" \
  > /etc/apt/sources.list.d/guardian-branch.list
apt update
apt install -y univention-guardian-server

systemctl is-active univention-guardian-server.service   # -> active
docker ps                                                # cerbos healthy
```

## UCS package builds on the main branch

A release tag on `main` builds the UCS packages `univention-guardian` and
`ucs-test-guardian` via repo-ng, see [Chart and Cerbos image](#chart-and-cerbos-image).
A push to `main` builds no package.

These packages are available in the internal apt repository:

```bash
deb [trusted=yes] http://omar.knut.univention.de/build2/ ucs_5.2-0-errata5.2-7/all/
deb [trusted=yes] http://omar.knut.univention.de/build2/ ucs_5.2-0-errata5.2-7/$(ARCH)/
```

and in the external errata test component, used by the jenkins tests.

The UCS version for the build system can be configured in `.gitlab-ci.yml`.

### New UCS patchlevel version

Update `UCS_VERSION` in `.gitlab-ci.yml` to the new patchlevel version.
Bump the MINOR version of the debian package version in
`univention-guardian/debian/changelog` with the distribution `UNRELEASED`,
for example `dch --newversion 1.2.0 --distribution UNRELEASED "Bump the version for UCS 5.2-8."`.
The next release tag releases that version.

### New UCS major/minor version

Once we have a new UCS major/minor version, for example `5.3-0`, we need to
create a new protected branch, for example `5.2`, for updates we might need
to ship for the old UCS version.

The `main` branch should always be for the newest UCS version.

Update `UCS_VERSION` in `.gitlab-ci.yml` to the new patchlevel version.
Bump the MAJOR version of the debian package version in
`univention-guardian/debian/changelog` as for a new patchlevel version.
Release tags build packages only from `main`; build updates for the old UCS version by hand.

And create a new component App version in the provider portal (test App Center)
for the corresponding UCS version.

## Linting

Run the hooks defined in `.pre-commit-config.yaml` and apply Ruff autofixes
locally:

```sh
prek run -a && ruff check --fix
```

To run them in the same image the pipeline uses, without installing anything:

```sh
docker compose run pre-commit
```

## Compiling and testing policies

Run a local `cerbos compile` from the repo root to check correctness of policies.
If you push changes to the files in `/policies` to your branch with an open MR,
this also runs in the test stage in the job `compile-policies`.
The policies use functions from our Cerbos patches,
so compile them with a binary built from `cerbos/`, not with the upstream image:

```sh
git submodule update --init
go build -C cerbos -o ../docker/cerbos/cerbos ./cmd/cerbos
./docker/cerbos/cerbos compile univention-guardian/policies
```

## Cerbos patches

`cerbos/` pins a commit of
[`authorization-engine/cerbos`](https://git.knut.univention.de/univention/dev/projects/authorization-engine/cerbos).
Its `patches` branch is the stack that Guardian `main` pins.
[`docs/cerbos/branches.html`](docs/cerbos/branches.html) steps through one upstream release.
GitLab shows its source, so open it in a browser from your checkout.

### Change a patch

1. In `cerbos/`, branch from the pinned commit,
   add a commit or a `git commit --fixup`,
   and rebase onto the upstream release under the stack.
2. Push the branch to `authorization-engine/cerbos`.
   Guardian CI clones the pinned commit from there.
3. Commit the new gitlink in Guardian and open a merge request
   with the range-diff of the old and new stack in its description:

   ```sh
   git -C cerbos fetch origin patches && \
   git -C cerbos range-diff origin/patches...HEAD
   ```

4. After the merge, check that `pin-patches` passed.
   It points `patches` at the new stack and tags it `stack/<base>/<n>`.

### Upgrade Cerbos

A nightly pipeline schedule on `main` opens the upgrade merge request from the branch `cerbos-patches`
when upstream has a newer release than the one under the stack.
Like Renovate, the job updates that merge request for a newer release,
and leaves it alone once someone else pushes to the branch.

1. Review the range-diff in its description and merge it.
2. For an upstream fix without a release,
   run a pipeline on `main` with `CERBOS_UPGRADE_TO=main`.

When a patch conflicts, the scheduled job fails.
Rebase by hand, then continue from step 2 of [Change a patch](#change-a-patch):

```sh
git -C cerbos fetch origin \
    --tags \
    main && \
git -C cerbos rebase \
    --onto <release> \
    "$(git -C cerbos merge-base HEAD origin/main)"
```

## Testing on UCS

Run the integration tests on a UCS VM that has the package installed:

```sh
univention-install ucs-test ucs-test-guardian
ucs-test -E dangerous -s guardian
```

## Releasing

The `.deb` is released like any other UCS package through the regular errata
process; the release mechanics are not Guardian-specific.

It is additionally published as the `univention-guardian` App Center component app.
For regular updates we do not need to make any changes on this component App.
For new minor or major UCS versions we need to create a corresponding App in the
provider portal (test App Center); see
[New UCS major/minor version](#new-ucs-majorminor-version).

### Chart and Cerbos image

The Helm chart and the Cerbos image share one release tag, `vX.Y.Z-nubusN`.

1. Read the upstream release `vX.Y.Z` under `cerbos/` on `main`:

   ```sh
   git -C cerbos fetch origin \
       --tags && \
   git -C cerbos describe \
       --tags \
       --match 'v[0-9]*' \
       --exclude '*-*' \
       --abbrev=0 \
       HEAD
   ```

2. Tag a commit on `main` with `vX.Y.Z-nubusN`,
   where `N` is one more than the last release on `vX.Y.Z`, and push the tag.
   The tag pipeline fails if `cerbos/` does not contain `vX.Y.Z`.
   Every release tag builds the Debian package.
   Annotate the tag with one changelog entry per line, without a bullet;
   a tag without annotation gets a generic entry:

   ```sh
   git tag \
       --annotate v0.58.0-nubus2 \
       --message "Bug #60216: Update Cerbos to 0.58.0." && \
   git push \
       origin \
       v0.58.0-nubus2
   ```

3. Check that the tag pipeline signed the image,
   copied it to `nubus/images/cerbos` and published the chart.
4. Check that `pin-release` committed the released image and the chart version to `main`.
   The commit sets the image in `values.yaml` and in
   `univention-guardian/conffiles/usr/share/univention-guardian-server/docker-compose.yaml`,
   which the errata build reads from Git.
   It adds the changelog entry under the next patch version,
   or releases an `UNRELEASED` top version, which may hold hand-written entries.
   `errata-import` and `errata-build` then build the package from `main`.
   `pin-release` fails if the tagged commit is not on `main` or `main` already pins this or a newer release,
   so after a failed errata build retry `errata-import`, not `pin-release`.

### Errata release

The [errata updates workflow](https://univention.gitpages.knut.univention.de/dev/internal/dev-handbook/errata-updates/index.html#errata-updates-workflow)
in the dev handbook describes the full process.
For this package it comes down to these steps:

1. Open a Bugzilla bug from the [bug template](#bug-template).
2. Merge the change, then push a release tag annotated with `Bug #<id>: <entry>`,
   see [Chart and Cerbos image](#chart-and-cerbos-image).
   `pin-release` writes the changelog entry,
   and `errata-import` and `errata-build` in the same tag pipeline build the package into the `errata<UCS_VERSION>` scope.
3. In `univention/dev/ucs`, on the branch named by `UCS_VERSION` in `.gitlab-ci.yml`,
   copy `doc/errata/staging/0template.yaml` to `doc/errata/staging/univention-guardian.yaml`,
   or `0security-template.yaml` if the update fixes CVEs.
   Fill in `src: univention-guardian`, the new package version in `fix:`, and the bug number in `bug:`.
   Commit it as `chore(univention-guardian): add advisory` with `Bug #<id>` as the body.
4. QA installs the package from the internal errata repository,
   runs the [ucs-test module](#testing-on-ucs), and sets the bug to `VERIFIED FIXED`.
   The errata release on Wednesday includes advisories whose bugs are `VERIFIED FIXED`.

#### Bug template

```text
Product:   UCS
Version:   UCS <UCS_VERSION>
Component: same as Bug #59669
Summary:   univention-guardian: Update Cerbos to <version>

The Cerbos container image of univention-guardian-server should be updated from <oldversion> to <version>.
Release notes: https://docs.cerbos.dev/cerbos/latest/releases/v<version>.html
Commit list: https://github.com/cerbos/cerbos/releases/tag/v<version>
```
