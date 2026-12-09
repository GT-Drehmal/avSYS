#!/bin/sh
# The chart of a release, packaged: ./hack/release-chart.sh v1.2.3 DIR
#
# v1.2.3 is chart version 1.2.3, running the images :v1.2.3. deploy/ is
# rendered again for that version (deploy/install.yaml is attached to the
# release), and the chart is packaged into DIR as avsys-1.2.3.tgz. It uses
# the helm installed, as HELM=helm ./hack/chart.sh does. The release job
# pushes what this makes; CI runs it on every change with a made-up
# version, so a release finds it working.
set -eu
cd "$(dirname "$0")/.."
tag=${1:?a version, as v1.2.3}
dir=${2:?a directory for the package}
case "$tag" in
  v[0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "$tag is not a version, as v1.2.3" >&2; exit 1 ;;
esac
version=${tag#v}
sed -i.orig -e "s/^version: .*/version: $version/" -e "s/^appVersion: .*/appVersion: $tag/" deploy/chart/Chart.yaml
rm -f deploy/chart/Chart.yaml.orig
HELM=helm ./hack/chart.sh render
grep -q "image: \"ghcr.io/gt-drehmal/avsys:$tag\"" deploy/install.yaml || {
  echo "deploy/install.yaml does not run ghcr.io/gt-drehmal/avsys:$tag" >&2; exit 1
}
helm package deploy/chart --destination "$dir"
test -f "$dir/avsys-$version.tgz"
