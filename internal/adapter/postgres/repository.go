package postgres

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go_hw/internal/domain"
	"time"
)

//go:embed migrations/001_movies.sql
var migration string

//go:embed migrations/002_movie_details.sql
var detailsMigration string

type database interface {
	Begin(context.Context) (pgx.Tx, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Close()
}

type Repository struct{ pool database }

func New(ctx context.Context, dsn string) (*Repository, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("database configuration: %w", err)
	}
	if err = waitForDatabase(ctx, pool.Ping); err != nil {
		pool.Close()
		return nil, fmt.Errorf("database connection: %w", err)
	}
	return &Repository{pool: pool}, nil
}
func (r *Repository) Close() { r.pool.Close() }

func (r *Repository) Migrate(ctx context.Context) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(75413951)"); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version BIGINT PRIMARY KEY)"); err != nil {
		return err
	}
	for i, migration := range []string{migration, detailsMigration} {
		version := i + 1
		var applied bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version=$1)", version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, migration); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES($1)", version); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func scan(row pgx.Row) (domain.Movie, error) {
	var m domain.Movie
	err := row.Scan(&m.ID, &m.Title, &m.Year, &m.Director, &m.Genre, &m.DurationMinutes, &m.WikidataID, &m.PosterImageURL, &m.Ratings)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, &domain.Error{Code: "not_found", Message: "movie not found"}
	}
	return m, err
}
func (r *Repository) GetMovie(ctx context.Context, id int) (domain.Movie, error) {
	return scan(r.pool.QueryRow(ctx, "SELECT id,title,year,director,genre,duration_minutes,wikidata_id,poster_image_url,ratings FROM movies WHERE id=$1", id))
}
func (r *Repository) GetLastMovie(ctx context.Context) (domain.Movie, error) {
	return scan(r.pool.QueryRow(ctx, "SELECT id,title,year,director,genre,duration_minutes,wikidata_id,poster_image_url,ratings FROM movies ORDER BY id DESC LIMIT 1"))
}
func (r *Repository) Save(ctx context.Context, m domain.Movie) error {
	_, err := r.pool.Exec(ctx, "INSERT INTO movies(id,title,year,director,genre,duration_minutes,wikidata_id,poster_image_url,ratings) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(id) DO UPDATE SET genre=EXCLUDED.genre,duration_minutes=EXCLUDED.duration_minutes,wikidata_id=EXCLUDED.wikidata_id,poster_image_url=EXCLUDED.poster_image_url,ratings=EXCLUDED.ratings", m.ID, m.Title, m.Year, m.Director, m.Genre, m.DurationMinutes, m.WikidataID, m.PosterImageURL, m.Ratings)
	return err
}

func (r *Repository) GetMovies(ctx context.Context, from, to int) ([]domain.Movie, error) {
	rows, err := r.pool.Query(ctx, "SELECT id,title,year,director,genre,duration_minutes,wikidata_id,poster_image_url,ratings FROM movies WHERE id BETWEEN $1 AND $2 ORDER BY id", from, to)
	if err != nil {
		return nil, err
	}
	return collectMovies(rows)
}

func (r *Repository) AllMovies(ctx context.Context) ([]domain.Movie, error) {
	rows, err := r.pool.Query(ctx, "SELECT id,title,year,director,genre,duration_minutes,wikidata_id,poster_image_url,ratings FROM movies ORDER BY id")
	if err != nil {
		return nil, err
	}
	return collectMovies(rows)
}
func (r *Repository) MoviesByIDs(ctx context.Context, ids []int) ([]domain.Movie, error) {
	values := make([]int64, len(ids))
	for i, id := range ids {
		values[i] = int64(id)
	}
	rows, err := r.pool.Query(ctx, "SELECT id,title,year,director,genre,duration_minutes,wikidata_id,poster_image_url,ratings FROM movies WHERE id = ANY($1::bigint[]) ORDER BY id", values)
	if err != nil {
		return nil, err
	}
	return collectMovies(rows)
}
func collectMovies(rows pgx.Rows) ([]domain.Movie, error) {
	defer rows.Close()
	movies := []domain.Movie{}
	for rows.Next() {
		var m domain.Movie
		if err := rows.Scan(&m.ID, &m.Title, &m.Year, &m.Director, &m.Genre, &m.DurationMinutes, &m.WikidataID, &m.PosterImageURL, &m.Ratings); err != nil {
			return nil, err
		}
		movies = append(movies, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return movies, nil
}

func waitForDatabase(ctx context.Context, ping func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ping(ctx); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *Repository) WithStartupLock(ctx context.Context, prepare func() error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(75413952)"); err != nil {
		return err
	}
	return prepare()
}
