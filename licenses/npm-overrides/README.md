# Licenses omitted from published npm packages

These are release-specific copies of upstream license notices for packages whose
npm tarballs omit a standalone license file. They do not replace an npm package's
own bundled license. `scripts/collect-licenses.py` checks the exact package name,
version, pinned source commit and SHA-256 of the copied license before using one.
The `SOURCE.json` file is included in the release alongside the notice.

The npm registry `gitHead` and tarball integrity were checked against the pinned
versions and `web/package-lock.json`. License bytes and original attribution are
preserved.

| Packages | npm version | Upstream publication commit |
|---|---|---|
| @heroicons/react | 2.0.16 | 790c1cfd809f428920a317e9f057ff2149a5ee6f |
| @tanstack/react-table, @tanstack/table-core | 8.9.3 | 38563b71a7bff6266105712bb5107b88aae5dce5 |
| @uiw/react-codemirror, @uiw/codemirror-theme-okaidia, @uiw/codemirror-extensions-classname, @uiw/codemirror-extensions-basic-setup, @uiw/codemirror-themes | 4.21.7 | 19629e6782d3b93f5888eb9b29e6d7ea6c5c06f9 |
| @schummar/icu-type-parser | 1.21.5 | de1cde15a76f4f60874dbe9b7c5395ae2d38b610 |
| toggle-selection | 1.0.6 | 466460c75ca40630d8de940490718247fce79a3e |

## toggle-selection provenance

The exact 1.0.6 publication declares `MIT` in its `package.json`, identifies
`sudodoki` as author and Aleksej Shvajka as contributor, but includes no standalone
license file. The official repository later published its full MIT notice at
commit `888650b271ee4937e2baff6a43bee744635601e3`. Its complete `index.js` is
byte-identical to the 1.0.6 publication and the installed npm package: both commits
reference Git blob `41f7ef11ebc8dc4aa8ed6a7ab01d07e9bfb439c2`.

The override copies that official notice without changing the author's copyright
line. Its metadata records both the publication commit and the later license
source, as well as the implementation hash. The source is not represented as a
LICENSE file present in the original 1.0.6 tarball.
