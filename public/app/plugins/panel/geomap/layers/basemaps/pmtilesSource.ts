import TileState from 'ol/TileState';
import VectorTile from 'ol/VectorTile';
import type RenderFeature from 'ol/render/Feature';
import VectorTileSource, { type Options as VectorTileSourceOptions } from 'ol/source/VectorTile';
import { createXYZ } from 'ol/tilegrid';
import { type Header, PMTiles } from 'pmtiles';

interface PMTilesVectorSourceOptions extends Omit<
  VectorTileSourceOptions<RenderFeature>,
  'maxZoom' | 'state' | 'tileGrid' | 'tileLoadFunction' | 'tileUrlFunction' | 'url' | 'urls'
> {
  /** A PMTiles archive served with HTTP range requests */
  url: string;
}

/**
 * Reads vector tiles straight out of one PMTiles archive with HTTP range requests. If the archive's
 * header can't be read the source moves to the `error` state with the cause in `getError()`.
 *
 * The tile grid stops at the archive's maximum zoom, so views zoomed further draw scaled-up tiles
 * from that zoom instead of requesting tiles the archive doesn't have.
 */
export class PMTilesVectorSource extends VectorTileSource<RenderFeature> {
  private readonly archive: PMTiles;
  private readonly archiveUrl: string;
  private loadError: unknown;

  constructor({ url, ...options }: PMTilesVectorSourceOptions) {
    super({ ...options, state: 'loading' });
    this.archiveUrl = url;
    this.archive = new PMTiles(url);
    // OpenLayers keys its tile cache on these, so anything unique to the tile will do
    this.setTileUrlFunction(([z, x, y]) => `${url}#${z}/${x}/${y}`);
    this.setTileLoadFunction((tile) => {
      if (tile instanceof VectorTile) {
        this.loadTile(tile);
      }
    });

    this.archive.getHeader().then(
      (header) => {
        this.fitTileGridToArchive(header);
        this.setState('ready');
      },
      (error) => {
        this.loadError = error;
        this.setState('error');
      }
    );
  }

  getArchiveUrl() {
    return this.archiveUrl;
  }

  /** Why the archive couldn't be opened, once the source is in the `error` state */
  getError() {
    return this.loadError;
  }

  /**
   * Must run before the source is `ready`: OpenLayers builds and caches its rendering grid from this
   * one the first time it draws the source.
   */
  private fitTileGridToArchive(header: Header) {
    const grid = this.getTileGrid();
    if (!grid) {
      return;
    }
    const minZoom = grid.getMinZoom();
    this.tileGrid = createXYZ({
      extent: grid.getExtent() ?? undefined,
      maxResolution: grid.getResolution(0),
      minZoom,
      maxZoom: Math.max(header.maxZoom, minZoom),
      tileSize: grid.getTileSize(minZoom),
    });
  }

  private loadTile(tile: VectorTile<RenderFeature>) {
    const [z, x, y] = tile.getTileCoord();
    tile.setLoader((extent, _resolution, projection) => {
      this.archive
        .getZxy(z, x, y)
        .then((response) => {
          if (!response) {
            tile.setFeatures([]);
            tile.setState(TileState.EMPTY);
            return;
          }
          tile.setFeatures(tile.getFormat().readFeatures(response.data, { extent, featureProjection: projection }));
        })
        .catch(() => tile.onError());
    });
  }
}
