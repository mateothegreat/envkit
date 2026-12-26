#!/bin/bash
# Update version.go with the specified version

set -e

TAG="${1:-dev}"

# Strip leading 'v' if present
TAG="${TAG#v}"

# Update version.go
sed -i '' "s/const version = .*/const version = \"$TAG\"/" cmd/envkit/version.go

echo "Updated version to: $TAG"
