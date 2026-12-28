import { useTranslation } from 'react-i18next';

import { AdminPageFrame } from '../components/admin-page-frame';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';

import QuotaList from './quota-list';
import UsageReport from './usage-report';

enum ModelGatewayTab {
  Usage = 'usage',
  Quotas = 'quotas',
}

const TabTriggerClass =
  'border-0.5 border-border-button text-text-secondary data-[state=active]:bg-bg-card';

// Each tab issues its own requests on mount, so the quotas are not fetched
// until the user opens that tab.
function AdminModelUsage() {
  const { t } = useTranslation();

  return (
    <AdminPageFrame title={t('admin.modelUsage')}>
        <Tabs defaultValue={ModelGatewayTab.Usage} className="flex min-w-0 flex-col">
          <TabsList className="w-fit max-w-full flex-wrap justify-start gap-2 bg-transparent p-0">
            <TabsTrigger
              value={ModelGatewayTab.Usage}
              className={TabTriggerClass}
            >
              {t('admin.modelGateway.usage')}
            </TabsTrigger>
            <TabsTrigger
              value={ModelGatewayTab.Quotas}
              className={TabTriggerClass}
            >
              {t('admin.modelGateway.quotas')}
            </TabsTrigger>
          </TabsList>

          <TabsContent value={ModelGatewayTab.Usage} className="mt-4 min-w-0">
              <UsageReport />
          </TabsContent>

          <TabsContent value={ModelGatewayTab.Quotas} className="mt-4 min-w-0">
              <QuotaList />
          </TabsContent>
        </Tabs>
    </AdminPageFrame>
  );
}

export default AdminModelUsage;
