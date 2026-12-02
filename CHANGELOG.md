# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).


## [2.8.0]

### Added
- The catalog push sends the build's Sanshain tag (`--tag`, `SANSHAIN_TAG`): Sanshain Service 2.20.0 keeps the push in that sanshain-branch instead of the present day; an older service gets the push again without it, with a warning ([sango-1011](https://github.com/paxel/sanshain-go/issues/27)).
- A require that Sanshain Service answers with `X-Sanshain-Upgrade` prints the proposal under an alert cat; a strict build does not fail on it ([sango-1012](https://github.com/paxel/sanshain-go/issues/28)).
- `sanshain-go upgrade` moves the pinned versions in `sanshain.yaml` to the newest ones none of the required endpoints breaks in, and a deprecated endpoint to its named replacement; it keeps comments and formatting and commits nothing. Needs Sanshain Service 2.20.0 ([sango-1012](https://github.com/paxel/sanshain-go/issues/28)).

---

Historical changes have been moved to [OLDER_CHANGES.md](OLDER_CHANGES.md).
