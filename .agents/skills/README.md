# Skills

| skill | when it fires |
| --- | --- |
| `newsletter-package` | installing and wiring this package **into an application** |
| `newsletter-release` | the gates, the manifest, a dependency, a version, a tag |

`newsletter-package` carries `audience: app` in its frontmatter: `aru skills:sync`
copies it into an application whose `go.mod` requires this package.
