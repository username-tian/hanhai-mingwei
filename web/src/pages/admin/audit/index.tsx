import { useTranslation } from 'react-i18next';

import { AdminPageFrame } from '../components/admin-page-frame';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';

import AuditArchiveList from './audit-archive-list';
import AuditEventList from './audit-event-list';

// Each tab issues its own requests on mount, so the archives are not fetched
// until the user opens that tab.
function AdminAudit() {
  const { t } = useTranslation();

  return (
    <AdminPageFrame title={t('admin.auditLog')}>
        <Tabs defaultValue="events" className="flex min-w-0 flex-col">
          <TabsList className="w-fit max-w-full flex-wrap justify-start gap-2 bg-transparent p-0">
            <TabsTrigger
              value="events"
              className="border-0.5 border-border-button text-text-secondary data-[state=active]:bg-bg-card"
            >
              {t('admin.audit.events')}
            </TabsTrigger>
            <TabsTrigger
              value="archives"
              className="border-0.5 border-border-button text-text-secondary data-[state=active]:bg-bg-card"
            >
              {t('admin.audit.archives')}
            </TabsTrigger>
          </TabsList>

          <TabsContent value="events" className="mt-4 min-w-0">
              <AuditEventList />
          </TabsContent>

          <TabsContent value="archives" className="mt-4 min-w-0">
              <AuditArchiveList />
          </TabsContent>
        </Tabs>
    </AdminPageFrame>
  );
}

export default AdminAudit;
