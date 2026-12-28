import { useTranslation } from 'react-i18next';

interface HomeWelcomeProps {
  // A built-in app introduces itself by its own name and description.
  title?: string;
  description?: string;
}

export function HomeWelcome({ title, description }: HomeWelcomeProps) {
  const { t } = useTranslation();

  return (
    <div className="text-center">
      <h1 className="text-2xl font-semibold text-text-title break-words">
        {title || t('explore.home.title')}
      </h1>
      <p className="mt-2 text-text-sub-title break-words">
        {description || t('explore.home.subtitle')}
      </p>
    </div>
  );
}
