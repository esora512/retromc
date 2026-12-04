# ADDONS: which addons to compile in (see README, Addons); by default the ones retromc always had
# Always build against the latest commit of the addon packages; GOPRIVATE skips the module proxy's cache so pushes show up immediately
# beta-map's retromc package lives on its retromc-addon branch (not on main yet); override with BETAMAP_BRANCH
export GOPRIVATE="${GOPRIVATE:+$GOPRIVATE,}github.com/esora512/*"
go get github.com/esora512/mc_bot_control@latest github.com/esora512/beta-map/retromc@${BETAMAP_BRANCH-retromc-addon} github.com/esora512/retromc-discord@latest || exit 1
go mod tidy || exit 1
go build -tags "${ADDONS-discord livemap bots}" -ldflags "-X main.GitCommit=$(git rev-parse --short HEAD) -X main.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
