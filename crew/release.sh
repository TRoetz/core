#!/bin/bash
# =============================================================================
# Windshift Crew Release Script
#
# Same pipeline as ./release.sh: npm ci + supply-chain checks, govulncheck,
# cross-compiled binaries, tar.gz/zip packages, provenance, signed checksums,
# multi-arch GHCR image and a GitHub release. The root script is sourced as a
# library (its main is guarded) and only the Crew-specific steps are
# overridden here. Crew is versioned independently with crew/vX.Y.Z tags.
# =============================================================================
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

# shellcheck source=../release.sh
source "$ROOT_DIR/release.sh"

# release.sh derives SCRIPT_DIR from $0 (this file); helpers such as
# ensure_node_runtime expect the repository root.
SCRIPT_DIR="$ROOT_DIR"

GHCR_REGISTRY="${CREW_GHCR_REGISTRY:-ghcr.io/windshiftapp/windshift-crew}"
GITHUB_REPO="${CREW_GITHUB_REPO:-$GITHUB_REPO}"
TAG_PREFIX="crew/"
CREW_PKG="./crew/cmd/crew"

# =============================================================================
# Version management: crew/vX.Y.Z tags, VERSION stays vX.Y.Z
# =============================================================================

get_git_tag() {
    local tag
    tag=$(git describe --tags --exact-match --match "${TAG_PREFIX}v*" HEAD 2>/dev/null || true)
    echo "${tag#"$TAG_PREFIX"}"
}

get_latest_tag() {
    local tag
    tag=$(git describe --tags --abbrev=0 --match "${TAG_PREFIX}v*" 2>/dev/null || true)
    echo "${tag#"$TAG_PREFIX"}"
}

# =============================================================================
# Build steps
# =============================================================================

build_frontend() {
    if [ "$SKIP_FRONTEND" = true ]; then
        log_info "Skipping Crew UI build"
        return 0
    fi

    log_step "1/7" "Building Crew console UI..."

    if [ "$DRY_RUN" = true ]; then
        log_info "[DRY-RUN] Would run: cd frontend && npm ci && npm run build:crew"
        return 0
    fi

    (
        cd frontend
        export VITE_APP_VERSION_CODE="$VERSION"
        export VITE_APP_VERSION_NAME="$RELEASE_NAME"
        npm ci
        run_frontend_supply_chain_checks
        npm run build:crew
    )

    [ -f "crew/web/dist/index.html" ] || die "Crew UI build failed: crew/web/dist/index.html not created"
    log_success "Crew UI built"
}

build_binary() {
    local goos="$1"
    local goarch="$2"

    local output_path="dist/binaries/crew-${goos}-${goarch}"
    [ "$goos" = "windows" ] && output_path="${output_path}.exe"

    log_info "  Building crew for ${goos}/${goarch}..."

    if [ "$DRY_RUN" = true ]; then
        log_info "  [DRY-RUN] Would build: $output_path"
        return 0
    fi

    export CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch"

    local version_clean="${VERSION#v}"
    local git_commit=$(git rev-parse --short HEAD)
    local build_date=$(date -u +'%Y-%m-%dT%H:%M:%SZ')
    local pkg="windshift/internal/version"
    local ldflags="-s -w -X ${pkg}.Version=${version_clean} -X ${pkg}.Commit=${git_commit} -X ${pkg}.Date=${build_date} -X '${pkg}.ReleaseName=${RELEASE_NAME}'"

    if go build -ldflags "$ldflags" -o "$output_path" "$CREW_PKG"; then
        local size=$(ls -lh "$output_path" | awk '{print $5}')
        log_success "  Built: $output_path ($size)"
    else
        log_error "  Failed to build crew for ${goos}/${goarch}"
        return 1
    fi
}

build_binaries() {
    log_step "2/7" "Building crew binaries..."

    dry_run_or_exec mkdir -p dist/binaries

    local failed_platforms=()
    for platform in "${PLATFORMS[@]}"; do
        IFS="/" read -r goos goarch <<< "$platform"
        build_binary "$goos" "$goarch" || failed_platforms+=("$platform")
    done

    if [ ${#failed_platforms[@]} -gt 0 ]; then
        for platform in "${failed_platforms[@]}"; do
            log_error "crew binary build failed for ${platform}"
        done
        die "crew binary builds failed for ${#failed_platforms[@]} platform(s)"
    fi

    log_success "crew binary builds complete"
}

# generate_checksums overrides the root version: Crew ships no DMG, and with
# pipefail a non-matching glob there would silently skip SHA256SUMS.txt.
generate_checksums() {
    log_step "7/9" "Generating checksums..."
    if [ "$DRY_RUN" = true ]; then
        log_info "[DRY-RUN] Would generate SHA256SUMS.txt"
        return 0
    fi
    local files=()
    local f
    for f in dist/releases/*.tar.gz dist/releases/*.zip dist/releases/PROVENANCE.txt; do
        [ -f "$f" ] && files+=("$(basename "$f")")
    done
    [ ${#files[@]} -gt 0 ] || die "No release packages to checksum"
    if command -v sha256sum >/dev/null 2>&1; then
        (cd dist/releases && sha256sum "${files[@]}" > SHA256SUMS.txt)
    else
        (cd dist/releases && shasum -a 256 "${files[@]}" > SHA256SUMS.txt)
    fi
    log_success "Generated SHA256SUMS.txt (${#files[@]} files)"
}

# make_zip <archive> <dir>: zip, falling back to PowerShell or Python where
# `zip` is unavailable (e.g. Git Bash on Windows).
make_zip() {
    if command -v zip >/dev/null 2>&1; then
        zip -q -r "$1" "$2" && return 0
    fi
    local py
    py="$(command -v python3 || command -v python || true)"
    if [ -n "$py" ] && "$py" -m zipfile -c "$1" "$2"; then
        return 0
    fi
    if command -v powershell.exe >/dev/null 2>&1 &&
        powershell.exe -NoProfile -Command "\$ErrorActionPreference='Stop'; Compress-Archive -Path '$2' -DestinationPath '$1' -Force"; then
        return 0
    fi
    log_error "zip, python or PowerShell Compress-Archive is required to package Windows releases"
    return 1
}

create_release_packages() {
    log_step "3/7" "Creating crew release packages..."

    dry_run_or_exec mkdir -p dist/releases

    if [ "$DRY_RUN" = true ]; then
        log_info "[DRY-RUN] Would create release packages for all built binaries"
        return 0
    fi

    for binary in dist/binaries/crew-*; do
        [ -f "$binary" ] || continue

        local basename=$(basename "$binary")
        local platform="${basename#crew-}"
        platform="${platform%.exe}"

        local package_name="crew-${VERSION}-${platform}"
        local package_dir="dist/releases/${package_name}"

        mkdir -p "$package_dir"

        if [[ "$platform" == *windows* ]]; then
            cp "$binary" "$package_dir/crew.exe"
        else
            cp "$binary" "$package_dir/crew"
        fi

        cp crew/README.md "$package_dir/"
        cp crew/crew.example.yaml "$package_dir/"
        cp LICENSE NOTICE "$package_dir/" 2>/dev/null || true

        if [[ "$platform" == *windows* ]]; then
            (cd dist/releases && make_zip "${package_name}.zip" "${package_name}")
            log_success "Created ${package_name}.zip"
        else
            (cd dist/releases && tar -czf "${package_name}.tar.gz" "${package_name}")
            log_success "Created ${package_name}.tar.gz"
        fi

        rm -rf "$package_dir"
    done
}

# Re-use the Windshift provenance writer, retitled and extended with the
# Crew Dockerfile base images.
eval "windshift_$(declare -f write_release_provenance)"
write_release_provenance() {
    windshift_write_release_provenance
    [ "$DRY_RUN" = true ] && return 0

    local provenance="dist/releases/PROVENANCE.txt"
    {
        echo "Windshift Crew release provenance"
        echo "================================="
        echo "tag: ${TAG_PREFIX}${VERSION}"
        tail -n +3 "$provenance"
        echo ""
        echo "crew/Dockerfile:"
        grep '^FROM ' crew/Dockerfile || true
    } > "${provenance}.tmp"
    mv "${provenance}.tmp" "$provenance"
}

build_docker() {
    log_step "6/7" "Building Docker image..."

    check_docker
    ensure_buildx

    log_info "Platforms: ${DOCKER_PLATFORMS}"
    log_info "Crew tags: ${GHCR_REGISTRY}:${VERSION}"

    build_docker_image "$GHCR_REGISTRY" "crew/Dockerfile" "Windshift Crew" true
}

create_github_release() {
    log_step "7/7" "Creating GitHub release..."

    check_gh_cli

    local tag="${TAG_PREFIX}${VERSION}"

    if [ "$DRY_RUN" = false ]; then
        [ -s dist/releases/SHA256SUMS.txt.asc ] || [ -s dist/releases/SHA256SUMS.txt.sig ] ||
            die "Refusing to publish a release without a SHA256SUMS.txt signature"
    fi

    if [ -z "$(get_git_tag)" ]; then
        create_git_tag "$tag"
    fi

    if [ "$DRY_RUN" = true ]; then
        log_info "[DRY-RUN] Would create GitHub release ${tag}"
        log_info "[DRY-RUN] Would upload assets from dist/releases/"
        return 0
    fi

    local assets=()
    for file in dist/releases/*.tar.gz dist/releases/*.zip dist/releases/SHA256SUMS.txt dist/releases/SHA256SUMS.txt.asc dist/releases/SHA256SUMS.txt.sig dist/releases/PROVENANCE.txt; do
        [ -f "$file" ] && assets+=("$file")
    done

    # --latest=false keeps the Windshift server release as the repo's "Latest".
    gh release create "$tag" \
        --repo "$GITHUB_REPO" \
        --title "Windshift Crew $VERSION" \
        --notes-file "$NOTES_FILE" \
        --latest=false \
        "${assets[@]}"

    log_success "GitHub release created: https://github.com/${GITHUB_REPO}/releases/tag/${tag}"
}

# =============================================================================
# Commands
# =============================================================================

cmd_build() {
    check_dependencies
    determine_version
    preflight_auth false false

    rm -rf dist/

    run_go_vulnerability_check
    build_frontend
    build_binaries
    create_release_packages
    generate_checksums

    echo ""
    log_success "Crew build complete! Artifacts in dist/"
    echo ""
    echo "Release packages:"
    ls -1 dist/releases/*.tar.gz dist/releases/*.zip 2>/dev/null | sed 's/^/  /' || echo "  (none)"
}

cmd_push() {
    check_dependencies
    check_docker
    determine_version

    if [ "$CONFIRM" = true ] && [ "$DRY_RUN" = false ]; then
        echo ""
        echo "Windshift Crew Docker Push: $VERSION"
        echo "This will build and push ${GHCR_REGISTRY}:${VERSION} (no GitHub release)."
        read -p "Continue? [y/N] " -n 1 -r
        echo
        [[ $REPLY =~ ^[Yy]$ ]] || exit 1
    fi

    preflight_auth true false

    run_go_vulnerability_check
    build_docker

    echo ""
    log_success "Push complete!"
    echo "  ${GHCR_REGISTRY}:${VERSION}"
}

cmd_release() {
    [ -n "$NOTES_FILE" ] || die "Release notes file required. Use: ./crew/release.sh release -v VERSION -n NOTES_FILE"
    [ -f "$NOTES_FILE" ] || die "Release notes file not found: $NOTES_FILE"

    check_dependencies
    check_docker
    check_gh_cli
    check_git_state
    determine_version
    preflight_release_signing

    if [ "$CONFIRM" = true ] && [ "$DRY_RUN" = false ]; then
        echo ""
        echo "Windshift Crew Release: ${TAG_PREFIX}${VERSION}"
        echo "This will build the Crew UI and binaries, sign checksums, push"
        echo "${GHCR_REGISTRY}:${VERSION}, tag ${TAG_PREFIX}${VERSION} and create a GitHub release."
        echo "Release notes: $NOTES_FILE"
        read -p "Continue? [y/N] " -n 1 -r
        echo
        [[ $REPLY =~ ^[Yy]$ ]] || exit 1
    fi

    preflight_auth true false

    rm -rf dist/

    run_go_vulnerability_check
    build_frontend
    build_binaries
    create_release_packages
    write_release_provenance
    generate_checksums
    sign_release_checksums
    build_docker
    create_github_release

    echo ""
    log_success "Release ${TAG_PREFIX}${VERSION} complete!"
    echo "GitHub: https://github.com/${GITHUB_REPO}/releases/tag/${TAG_PREFIX}${VERSION}"
    echo "Docker: docker pull ${GHCR_REGISTRY}:${VERSION}"
}

show_help() {
    cat << 'EOF'
Windshift Crew Release Script (wraps ./release.sh)

Usage: ./crew/release.sh <command> [options]

Commands:
  build       Build Crew UI, binaries and packages locally (no publish)
  push        Build and push the windshift-crew Docker image only
  release     Full release: binaries + Docker + crew/vX.Y.Z tag + GitHub release

Options:
  -v, --version VERSION   Crew version (e.g., v0.1.0 -> tag crew/v0.1.0).
                          Defaults to the crew/v* tag on HEAD or the next patch.
  -n, --notes FILE        Release notes markdown file (required for 'release')
  --release-name NAME     Human-readable release name
  --dry-run               Preview without executing
  --skip-frontend         Skip Crew UI build (use existing crew/web/dist)
  --skip-security-checks  Skip npm signature/audit and govulncheck
  -y, --yes               Skip confirmation prompts
  -h, --help              Show this help

Environment:
  CREW_GHCR_REGISTRY      Image name (default ghcr.io/windshiftapp/windshift-crew)
  CREW_GITHUB_REPO        GitHub repo for the release (default: same as ./release.sh)
  RELEASE_GPG_KEY / RELEASE_SSH_KEY / RELEASE_SIGNING_IDENTITY
                          Checksum signing, as for ./release.sh

Examples:
  ./crew/release.sh build
  ./crew/release.sh push -v v0.1.0-dev
  ./crew/release.sh release -v v0.1.0 -n crew/releases/v0.1.0.md
EOF
}

main() {
    parse_args "$@"

    [ -f "crew/cmd/crew/main.go" ] || die "Run from a Windshift checkout containing crew/"

    case "$COMMAND" in
        build|push|release) ensure_node_runtime ;;
    esac

    case "$COMMAND" in
        build)   cmd_build ;;
        push)    cmd_push ;;
        release) cmd_release ;;
        help|-h|--help) show_help ;;
        *)       die "Unknown command: $COMMAND (use --help for usage)" ;;
    esac
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
    main "$@"
fi