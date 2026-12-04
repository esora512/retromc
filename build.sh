# ADDONS: which addons to compile in (see README, Addons); by default the ones retromc always had
go build -tags "${ADDONS-discord livemap bots}" -ldflags "-X main.GitCommit=$(git rev-parse --short HEAD) -X main.BuildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
