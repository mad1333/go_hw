package postgres

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v4"
	"go_hw/internal/domain"
)

func TestUpgradeAndQueries(t *testing.T) {
	ctx := context.Background()
	pool, err := pgxmock.NewPool()
	if err != nil {
		t.Fatal(err)
	}
	repo := &Repository{pool: pool}
	defer repo.Close()
	pool.ExpectBegin()
	pool.ExpectExec("pg_advisory_xact_lock").WillReturnResult(pgxmock.NewResult("SELECT", 1))
	pool.ExpectExec("CREATE TABLE").WillReturnResult(pgxmock.NewResult("CREATE", 0))
	pool.ExpectQuery("SELECT EXISTS").WithArgs(1).WillReturnRows(pool.NewRows([]string{"exists"}).AddRow(true))
	pool.ExpectQuery("SELECT EXISTS").WithArgs(2).WillReturnRows(pool.NewRows([]string{"exists"}).AddRow(false))
	pool.ExpectExec("ALTER TABLE movies").WillReturnResult(pgxmock.NewResult("ALTER", 0))
	pool.ExpectExec("INSERT INTO schema_migrations").WithArgs(2).WillReturnResult(pgxmock.NewResult("INSERT", 1))
	pool.ExpectCommit()
	if err := repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	pool.ExpectBegin()
	pool.ExpectExec("75413952").WillReturnResult(pgxmock.NewResult("SELECT", 1))
	pool.ExpectRollback()
	if err := repo.WithStartupLock(ctx, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	genre := "Drama"
	m := domain.Movie{ID: 1, Title: "Solaris", Year: 1972, Director: "Tarkovsky", Genre: &genre}
	pool.ExpectExec("INSERT INTO movies.*ON CONFLICT.*DO UPDATE").WithArgs(m.ID, m.Title, m.Year, m.Director, m.Genre, m.DurationMinutes, m.WikidataID, m.PosterImageURL, m.Ratings).WillReturnResult(pgxmock.NewResult("INSERT", 1))
	if err := repo.Save(ctx, m); err != nil {
		t.Fatal(err)
	}
	cols := []string{"id", "title", "year", "director", "genre", "duration_minutes", "wikidata_id", "poster_image_url", "ratings"}
	result := func() *pgxmock.Rows {
		return pool.NewRows(cols).AddRow(m.ID, m.Title, m.Year, m.Director, &genre, (*int32)(nil), (*string)(nil), (*string)(nil), (*float64)(nil))
	}
	pool.ExpectQuery("FROM movies WHERE id BETWEEN").WithArgs(1, 2).WillReturnRows(result())
	pool.ExpectQuery("FROM movies ORDER BY id$").WillReturnRows(result())
	pool.ExpectQuery("FROM movies WHERE id = ANY").WithArgs([]int64{1}).WillReturnRows(result())
	for _, read := range []func() ([]domain.Movie, error){
		func() ([]domain.Movie, error) { return repo.GetMovies(ctx, 1, 2) },
		func() ([]domain.Movie, error) { return repo.AllMovies(ctx) },
		func() ([]domain.Movie, error) { return repo.MoviesByIDs(ctx, []int{1}) },
	} {
		movies, err := read()
		if err != nil || len(movies) != 1 || movies[0].Genre == nil || *movies[0].Genre != genre || movies[0].Ratings != nil {
			t.Fatalf("%+v %v", movies, err)
		}
	}
	pool.ExpectQuery("ORDER BY id DESC LIMIT 1").WillReturnRows(result())
	if last, err := repo.GetLastMovie(ctx); err != nil || last.ID != 1 {
		t.Fatalf("%+v %v", last, err)
	}
	pool.ExpectQuery("WHERE id=").WithArgs(2).WillReturnError(pgx.ErrNoRows)
	if _, err := repo.GetMovie(ctx, 2); domain.Code(err) != "not_found" {
		t.Fatal(err)
	}
	if err := pool.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
