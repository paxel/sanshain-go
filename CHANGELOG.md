# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).


## [2.10.0]

### Added
- A provide that Sanshain Service 2.22.0 refuses because it breaks without a new major, or changes a GA, prints the compatibility report on stderr after the refusal: every break, and for OpenAPI a proposal that keeps the old endpoint; the provide still fails ([sango-1014](https://github.com/paxel/sanshain-go/issues/32)).
- `sanshain-go compatibility` prints the compatibility report of every spec without providing it and exits 1 when one would be refused; an older service gets one warning line ([sango-1014](https://github.com/paxel/sanshain-go/issues/32)).

### Internal
- Go toolchain 1.27.4 → 1.27.5, which builds the released binaries.
- Workflow actions: paxel/gates v1.4.1 → v1.6.1 ([sango-1015](https://github.com/paxel/sanshain-go/issues/33)).

---

Historical changes have been moved to [OLDER_CHANGES.md](OLDER_CHANGES.md).
