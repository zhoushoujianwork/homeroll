# Offline place names

The bundled `cities.tsv.gz` is derived from the [GeoNames geographical database](https://www.geonames.org/) under [Creative Commons Attribution 4.0](https://creativecommons.org/licenses/by/4.0/). GeoNames provides the source data without warranty and does not endorse this application.

The 2026-12-27 extract uses [cities15000.zip](https://download.geonames.org/export/dump/cities15000.zip) and [CN.zip](https://download.geonames.org/export/dump/alternatenames/CN.zip). The build script in `scripts/build_places.py` selects populated places, excludes subdivisions, localizes names where possible, disambiguates shared names, rounds city centers to four decimal places, retains the IANA time zone, and compresses the result. Names and time zones indicate proximity to city centers and do not establish administrative boundaries.
