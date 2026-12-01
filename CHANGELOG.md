# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).


## [2.7.0]

### Added
- A provide sends the git branch it was built from (`-branch`, `SANSHAIN_BRANCH`, else the CI runner or the repository's git `HEAD`) and the target branch of its pull or merge request ([sango-1010](https://github.com/paxel/sanshain-go/issues/25)).
- Every require sends the hash of the `requires` section, so Sanshain Service 2.18.0 numbers the Consumer's require-set versions ([sango-1010](https://github.com/paxel/sanshain-go/issues/25)).
- A service before 2.18.0 that refuses the branch or the hash gets the call again without it, with a warning ([sango-1010](https://github.com/paxel/sanshain-go/issues/25)).

### Internal
- go.yaml.in/yaml v3.0.6 → v4.0.0, on its classic API ([sango-1009](https://github.com/paxel/sanshain-go/issues/23)).
- Workflow actions: paxel/gates v1.2.0 → v1.4.1, actions/setup-go v7.0.0 → v7.1.0, ossf/scorecard-action v2.5.0 → v2.6.0, github/codeql-action v4.39.3 → v4.39.5 ([sango-1009](https://github.com/paxel/sanshain-go/issues/23)).

---

Historical changes have been moved to [OLDER_CHANGES.md](OLDER_CHANGES.md).
