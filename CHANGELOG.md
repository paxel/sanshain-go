# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).


## [2.9.0]

### Added
- A `requires` entry's `outputFile` names the file the require writes inside `outputDirectory`, so adding an endpoint no longer renames it ([sango-1013](https://github.com/paxel/sanshain-go/issues/30)).

### Changed
- Two `requires` entries that write the same file are refused when `sanshain.yaml` is read, naming both; before, the later one overwrote the earlier ([sango-1013](https://github.com/paxel/sanshain-go/issues/30)).

---

Historical changes have been moved to [OLDER_CHANGES.md](OLDER_CHANGES.md).
