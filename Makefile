# Raccourcis (sur Mac, `make` est fourni avec les outils Xcode).
# Exemple : make server   puis, dans un autre onglet :   make bots

.PHONY: deps server server-memory client client-ws bots bots-ws ranking test test-db build

deps:            ## télécharge les dépendances (à faire une fois)
	go mod tidy

server:          ## serveur avec MySQL + MongoDB (définir STARDUST_MYSQL avant)
	go run ./cmd/server

server-memory:   ## serveur sans base de données (démonstration)
	go run ./cmd/server -storage memory

client:          ## jouer dans le terminal — transport 1 : TCP
	go run ./cmd/client

client-ws:       ## jouer dans le terminal — transport 2 : WebSocket
	go run ./cmd/client -transport ws

bots:            ## 4 bots jouent une partie en TCP
	go run ./cmd/client -bots 4

bots-ws:         ## 4 bots jouent une partie en WebSocket
	go run ./cmd/client -bots 4 -transport ws

ranking:         ## affiche le classement (API REST)
	go run ./cmd/client -ranking

test:            ## tests automatiques (sans base de données)
	go test ./...

test-db:         ## tests sur les vraies bases (STARDUST_TEST_MYSQL et STARDUST_TEST_MONGO)
	go test ./internal/dao -v

build:           ## binaires dans bin/
	go build -o bin/stardust-server ./cmd/server
	go build -o bin/stardust-client ./cmd/client
