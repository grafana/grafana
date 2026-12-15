import { createContext, type ReactNode, useContext, useMemo } from 'react';
import { useToggle } from 'react-use';

import { ThemeSelectorDrawer } from '../../ThemeSelector/ThemeSelectorDrawer';
import { NewsContainer } from '../News/NewsDrawer';

interface ProfileDrawers {
  toggleNews: () => void;
  toggleTheme: () => void;
}

const ProfileDrawersContext = createContext<ProfileDrawers | null>(null);

/**
 * Owns the profile menu's drawers, so they outlive a menu that closes when they open, as the undocked mega menu
 * does. Wrap a profile menu in one, or put one above where several menus share it.
 */
export function ProfileDrawersProvider({ children }: { children: ReactNode }) {
  const [showNews, toggleNews] = useToggle(false);
  const [showTheme, toggleTheme] = useToggle(false);
  const value = useMemo(() => ({ toggleNews, toggleTheme }), [toggleNews, toggleTheme]);

  return (
    <ProfileDrawersContext.Provider value={value}>
      {children}
      {showNews && <NewsContainer onClose={toggleNews} />}
      {showTheme && <ThemeSelectorDrawer onClose={toggleTheme} />}
    </ProfileDrawersContext.Provider>
  );
}

export function useProfileDrawers() {
  const drawers = useContext(ProfileDrawersContext);
  if (!drawers) {
    throw new Error('useProfileDrawers must be used within a ProfileDrawersProvider');
  }
  return drawers;
}
