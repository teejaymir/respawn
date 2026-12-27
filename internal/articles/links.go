// Linking of published articles in the main menu ("Infos") and the footer. Both appear on every page, so
// the links are kept in memory (internal/layoutcache).

package articles

import (
	"context"

	"respawn/web"
)

// Links returns the current links (for web.Options.ArticleLinks).
func (s *Service) Links() web.ArticleLinks { return s.links.Get() }

// ReloadLinks reads the links for menu and footer anew. The service does that itself after every change.
func (s *Service) ReloadLinks(ctx context.Context) error { return s.links.Reload(ctx) }

// loadLinks assigns the published articles to the footer and the info menu, in the order set by the orga.
func (s *Service) loadLinks(ctx context.Context) (web.ArticleLinks, error) {
	publishedArticles, err := s.store.ListPublished(ctx)
	if err != nil {
		return web.ArticleLinks{}, err
	}
	links := web.ArticleLinks{HasPublishedArticles: len(publishedArticles) > 0}
	for _, article := range publishedArticles {
		link := web.Link{Title: article.Title, URL: article.URL()}
		switch article.Placement {
		case PlacementFooter:
			links.Footer = append(links.Footer, link)
		case PlacementInfoMenu:
			links.InfoMenu = append(links.InfoMenu, link)
		}
	}
	return links, nil
}
