# HatiKaGo

A Go backend API template inspired by the ABP Framework: layered architecture, multi-tenancy, JWT auth and audit logging, built on Gin and GORM.

The template itself lives in [`hatika-go/`](./hatika-go), which has its own README with the full project structure, setup steps and endpoint list.

## Highlights

- Domain-driven, clean architecture (domain, application, infrastructure, interfaces)
- Multi-tenancy support
- JWT authentication and authorization
- Audit fields (CreatedBy, CreatedAt, UpdatedBy, UpdatedAt)
- Repository pattern on GORM and PostgreSQL
- Validation and centralized error handling

## Quick start

```bash
cd hatika-go
go mod download
cp config/.env.example config/.env   # then set your database settings
go run cmd/api/main.go
```

Requires Go 1.21+ and PostgreSQL 13+.

## License

Apache-2.0
