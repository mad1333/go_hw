package usecase

import (
	"context"
	"errors"
	"go_hw/internal/domain"
	"testing"
)

type memoryMovies map[int]domain.Movie

func (m memoryMovies) GetMovies(_ context.Context, from, to int) ([]domain.Movie, error) {
	rows := []domain.Movie{}
	for i := from; i <= to; i++ {
		if movie, ok := m[i]; ok {
			rows = append(rows, movie)
		}
	}
	return rows, nil
}
func (m memoryMovies) GetLastMovie(context.Context) (domain.Movie, error) {
	var last domain.Movie
	for _, movie := range m {
		if movie.ID > last.ID {
			last = movie
		}
	}
	return last, nil
}
func (m memoryMovies) Save(_ context.Context, movie domain.Movie) error {
	m[movie.ID] = movie
	return nil
}

func TestRefreshExistingAndReadCatalog(t *testing.T) {
	ctx := context.Background()
	genre := "Drama"
	repo := memoryMovies{1: {ID: 1, Title: "Solaris"}}
	upstream := providerFunc(func(_ context.Context, id int) (domain.Movie, error) {
		switch id {
		case 1:
			return domain.Movie{ID: 1, Title: "Solaris", Genre: &genre}, nil
		case 2:
			return domain.Movie{ID: 2, Title: "Stalker"}, nil
		default:
			return domain.Movie{}, &domain.Error{Code: "not_found", Message: "missing"}
		}
	})
	sync := NewSynchronizer(upstream, repo)
	for i := 0; i < 2; i++ {
		if err := sync.Sync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	s := NewStored(repo)
	movies, err := s.LoadMovies(ctx, 1, 3)
	var partial *domain.PartialError
	if len(repo) != 2 || len(movies) != 2 || movies[0].Genre == nil || *movies[0].Genre != genre || movies[1].Genre != nil || !errors.As(err, &partial) || partial.Failures[0].ID != 3 {
		t.Fatalf("%+v %v", movies, err)
	}
	if _, err = s.LoadMovies(ctx, 0, 2); domain.Code(err) != "invalid_argument" {
		t.Fatal(err)
	}
	if last, err := s.GetLastMovie(ctx); err != nil || last.ID != 2 {
		t.Fatalf("%+v %v", last, err)
	}
}
