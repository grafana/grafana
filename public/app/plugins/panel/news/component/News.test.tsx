import { render, screen } from '@testing-library/react';

import { arrayToDataFrame, DataFrameView } from '@grafana/data';

import { type NewsItem } from '../types';

import { News } from './News';

const newsItem: NewsItem = {
  date: Date.UTC(2026, 0, 1),
  title: 'Grafana news title',
  link: 'https://grafana.com/blog/news',
  content: '<p>News content</p>',
};

describe('News', () => {
  it.each([
    ['', 'https://grafana.com/blog/news'],
    [' \n\t ', 'https://grafana.com/blog/news'],
    ['Grafana news title', 'Grafana news title'],
  ])('names the article and link for title %j', (title, name) => {
    const data = new DataFrameView<NewsItem>(arrayToDataFrame([{ ...newsItem, title }]));
    render(<News data={data} index={0} width={800} />);

    expect(screen.getByRole('link', { name })).toHaveAttribute('href', 'https://grafana.com/blog/news');
    expect(screen.getByRole('article')).toHaveAccessibleName(name);
  });
});
