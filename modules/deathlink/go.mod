module github.com/bloomyindev/ilots-manager/modules/deathlink

go 1.27.4

require (
	github.com/a-h/templ v0.3.1020
	github.com/bloomyindev/ilots-manager/modules/sdk v0.0.0
)

require github.com/extism/go-pdk v1.1.3 // indirect

replace github.com/bloomyindev/ilots-manager/modules/sdk => ../sdk
