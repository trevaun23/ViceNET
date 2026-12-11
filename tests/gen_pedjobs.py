import re,sys
rows=[l.rstrip('\n').split('|') for l in open('/home/claude/vicenet/companion/pedmodels_data.txt') if '|' in l and not l.startswith('#')]
AREAS={'aa':'','ab':'','ct':'','dt':'','ha':'','kl':'','lc':'','lx':'','mc':'','ob':'','pg':'','rr':'','sy':'','wb':'','yh':'','bv':'','ca':'','kc':'','vb':'','vc':'','vd':'','ws':'','di':'','dl':'','ap':'','ff':'','li':'','lp':''}
AREANAME={'pg':'Port Gellhorn','kl':'the Keys','ob':'Ocean Beach','lx':'Little Cuba' ,'vd':'Vice City','vb':'Vice Beach','di':'Dalton Island','yh':'the Y Hotel','ha':'Little Haiti'}
# venue / brand words -> nice names
VEN=[('nine1nine','the Nine 1 Nine club'),('stripclubdelights','the Delights strip club'),('stripclub','a strip club in Port Gellhorn'),
('burgershot','Burger Shot'),('tacobomb','Taco Bomb'),('pollodiablo','Pollo Diablo'),('homeslice','Homeslice pizza'),('milkking','Milk King'),
('frankswaffles',"Frank's Waffles"),('hankswaffles',"Hank's Waffles"),('alderneyjoes',"Alderney Joe's"),('chaceys',"Chacey's"),('peewees',"Pee Wee's"),
('fastfoodmarbles',"Marbles"),('ammunation','Ammu-Nation'),('fleeca','Fleeca Bank'),('cellerica','Cellerica'),('sprunk','Sprunk'),('barnaclebeauties','Barnacle Beauties salon'),
('crosstowncutz','Crosstown Cutz barbershop'),('kurtsbarber',"Kurt's barbershop"),('sarasunisexsalon',"Sara's Unisex Salon"),('pearlhousesalon','Pearl House salon'),
('salonbelle','Salon Belle'),('salonperez','Salon Perez'),('salonparez','Salon Perez'),('clipfade','Clip & Fade barbershop'),('oomph','Oomph'),('yhotel','the Y Hotel'),
('eris','Eris shoes'),('scooterbros','Scooter Bros'),('speedway','the speedway'),('oceanarium','the oceanarium'),('thevault','The Vault'),('gabrielwexler','Gabriel Wexler'),
('lpl','LPL'),('ltf','LTF')]
def venue(t):
    for k,v in VEN:
        if k in t: return v
    return ''
# service job keywords, most specific first: (keyword, job)
JOBS=[
('dancernine1nine','exotic dancer (stripper) at the Nine 1 Nine club'),('bartendernine1nine','bartender at the Nine 1 Nine club'),
('stripclubdancers','exotic dancer (stripper) at a strip club'),('stripclubbarstaff','bartender at a strip club'),('stripclubdelights','staff at the Delights strip club'),
('bikinicarwash','bikini car wash girl'),('starlet','aspiring actress (starlet)'),('flightschool','flight school instructor'),('attractionsstaff','attraction staff at a tourist attraction'),
('waitingstaffformal','waiter at an upscale restaurant'),('waitstaff','waiter/waitress'),
('airlineattendant','flight attendant'),('airboatdriver','airboat tour driver'),('airfieldoperator','airfield operator'),('airplanepilot','airline pilot'),('armoredtruckdriver','armored truck driver'),
('artmuseumstaff','art museum staff'),('attractionstaffmaintenance','maintenance worker at a tourist attraction'),('attractionstaffzookeeper','zookeeper'),
('banktellerhigh','bank teller at an upscale bank'),('banktellerlow','bank teller'),('banktellermid','bank teller'),('fleecabankteller','bank teller at Fleeca Bank'),
('barhipsterstaff','bartender at a hipster bar'),('baristacuban','barista at a Cuban coffee shop'),('baristafranchise','barista at a chain coffee shop'),('baristahipstaff','barista at a hip coffee shop'),
('barstaffthevault','bartender at The Vault'),('barstaffevents','event bartender'),('barstaffformal','bartender at an upscale bar'),('barstaff','bartender'),('bartenderdive','bartender at a dive bar'),('bartendergeneralsexy','bartender'),
('bouncer','nightclub bouncer'),('bridgeoperator','bridge operator'),('carrentalstaff','car rental agent'),('carwashstaff','car wash attendant'),('cattlerancher','cattle rancher'),
('cellericatenders','Cellerica bartender'),('cemeterycaretaker','cemetery caretaker'),('clothingshoplow','clothing store clerk'),('clubdj','nightclub DJ'),
('elitecoastguard','Coast Guard (elite tactical)'),('coastguardtactical','Coast Guard tactical team member'),('coastguardboat','Coast Guard boat crew'),('coastguard','Coast Guard officer'),
('concessionstaff','concession stand worker'),('constructionsupervisor','construction site supervisor'),('construction','construction worker'),('contractor','building contractor'),
('countryclubstaffbar','bartender at the country club'),('countryclubstaffmaintenance','groundskeeper at the country club'),('countryclubstaffrestaurant','waiter at the country club restaurant'),('countryclubstaff','country club staff'),
('delicafe','deli & cafe counter worker'),('delistaffethnic','deli worker'),('delistaffhealthy','health-food deli worker'),
('deliverydrivercorporate','delivery driver for a shipping company'),('deliverydriverfood','food delivery driver'),('deliverydriverindependent','independent delivery driver'),
('djbeach','beach party DJ'),('djhiphop','hip-hop DJ'),('djtechno','techno DJ'),('dockworker','dock worker'),
('drivercoachbus','coach bus driver'),('driverbus','bus driver'),('driverferry','ferry driver'),('driverprivate','private chauffeur'),('drivertrain','train driver'),('driver_truck','truck driver'),
('emt','EMT / paramedic'),('equestrianstaff','stable hand at an equestrian center'),('factoryworkerskilled','skilled factory worker'),('factoryworker','factory worker'),
('farmworkerdairy','dairy farm worker'),('farmworkermigrant','migrant farm worker'),('farmworkerrural','farm worker'),('foodtruckstaff','food truck cook'),
('funeralhomestaff','funeral home attendant'),('gasstation','gas station attendant'),('genmechanic','mechanic'),('genmech','mechanic'),('golfercaddy','golf caddy'),
('gymstaffhigh','personal trainer at an upscale gym'),('gymstaffcasual','gym staff'),('helipadoperator','helipad operator'),
('hotelstaffbell','hotel bellhop'),('hotelstaffvaletsupervisor','valet supervisor at the Y Hotel'),('hotelstaffvalet','hotel valet'),('hotelstafffrontdesk','hotel front desk clerk'),('hotelstaffconcierge','hotel concierge'),
('hotelstaffhousekeeper','hotel housekeeper'),('hotelstaffrestauranthost','hotel restaurant host'),('hotelstaffsecurity','hotel security guard'),('hotelstaff','hotel staff'),
('industrialcleaner','industrial cleaner'),('cleaner','cleaner / janitor'),('jewelrystorelow','jewelry store clerk'),('junkyardstaff','junkyard worker'),
('kitchenstaffcasual','line cook'),('kitchenstaffformal','restaurant cook'),('labresearcher','lab researcher'),('landscaper','landscaper'),('loggingworker','logging worker'),
('lplsecurity','security guard (LPL)'),('mansionstaffhousekeeper','housekeeper at a mansion'),('daltonislandhousekeeper','housekeeper on Dalton Island'),
('marinaattendantformal','marina attendant'),('marinastaff','marina staff'),('medicalstaff','nurse / medical staff'),('migrantworker','migrant day laborer'),
('municipalworkerservice','city service worker'),('municipalworker','city public works employee'),('navydressuniform','Navy sailor (dress uniform)'),('navycasual','Navy sailor'),('navycombat','Navy service member'),('navypilot','Navy pilot'),
('oceanariumstaffwetsuit','oceanarium diver'),('oceanariumstaffgeneral','oceanarium staff'),('officeworkersecurityreception','office security receptionist'),('officeworker','office worker'),
('operatorferry','ferry operator'),('parkingattendant','parking attendant'),('pawnshopstaff','pawn shop clerk'),('photographer','photographer'),('postalworker','postal worker'),
('prisoner','prison inmate'),('privatesecuritybodyguard','private bodyguard'),('privatesecurity','private security guard'),
('restaurantstaffbeachclub','waiter at a beach club restaurant'),('restaurantstaffcasual','waiter at a casual restaurant'),('restaurantstafffancymid','waiter at a nice restaurant'),
('restaurantstaffhost','restaurant host'),('restaurantstafficecream','ice cream shop worker'),('restaurantstaffruraldinner','waitress at a roadside diner'),
('sanitationworker','sanitation worker (garbage collector)'),('scrapyardstaff','scrapyard worker'),('securityguardbank','bank security guard'),('securityguardprison','prison guard'),
('securityguardwarehouse','warehouse security guard'),('securityguardzoo','zoo security guard'),('securityguardgolfmarshal','golf course marshal'),('securityguard','security guard'),
('shootinglodgestaff','shooting lodge staff'),('shootingrangeworker','shooting range attendant'),('shopelectronics','electronics store clerk'),('shopkeeperartisanal','artisanal shop owner'),
('shopkeeperbodega','bodega clerk'),('shopkeepercarsales','car salesperson'),('shopkeeperclothing','clothing store clerk'),('shopkeeperconveniencestore','convenience store clerk'),
('shopkeepereris','shoe store clerk at Eris'),('shopkeeperfleamarket','flea market vendor'),('shopkeeperjewelry','jewelry store clerk'),('shopkeeperseafoodvendor','seafood vendor'),
('shopkeepershoestaff','shoe store clerk'),('shopkeeperthrift','thrift store clerk'),('shopliquor','liquor store clerk'),('spastaff','spa attendant'),('speedwaystaff','speedway staff'),
('sprunksecurity','security guard at Sprunk'),('taxidriver','taxi driver'),('tollboothattendant','toll booth attendant'),('towtruckdriver','tow truck driver'),
('utilitiesworker','utilities worker'),('valet','valet'),('warehouseworker','warehouse worker'),('winerystaff','winery staff'),('yachtcaptain','yacht captain'),('yachtcrew','yacht crew'),('yacht_staff','yacht crew'),
('tattooparlour','tattoo artist'),('tattoopatron',None),('kurtsbarber','barber'),('crosstowncutz','barber'),('clipfade','barber'),('salon','hair stylist'),('barnaclebeauties','beautician'),
('psychic','psychic / fortune teller'),('musicianrock','rock musician'),('firefighter','firefighter'),('tacticalheavy','police SWAT officer'),('tacticallight','police tactical officer'),
('prison_guard','prison guard'),('guard_prison','prison guard'),('barstaff_low','bartender'),('mutandis_agents','federal agent'),('armoredswat','SWAT officer'),('lightarmoredswat','SWAT officer'),
('parkranger','park ranger'),('wildernessranger','wilderness ranger'),('policeboat','marine patrol officer (police)'),('policedispatch','police dispatcher'),('policehelicopter','police helicopter pilot'),
('policebike','bicycle patrol police officer'),('policebeach','beach patrol police officer'),('policeairporttactical','airport police tactical officer'),('policeairport','airport police officer'),('policelighttactical','police tactical officer'),('policeambient','police officer'),
('dirtycops','corrupt cop'),('burgershotstaff','Burger Shot worker'),('tacobomb','Taco Bomb worker'),('pollodiablostaff','Pollo Diablo worker'),('homeslice','Homeslice pizza worker'),
('milkking','Milk King worker'),('frankswaffles',"Frank's Waffles worker"),('hankswafflesstaff',"Hank's Waffles worker"),('alderneyjoes',"Alderney Joe's worker"),('chaceysstaff',"Chacey's worker"),
('peeweesstaff',"Pee Wee's worker"),('fastfoodmarbles','Marbles fast food worker'),('ammunation','Ammu-Nation clerk'),('scooterbros','Scooter Bros rental worker'),('gabrielwexler',"Gabriel Wexler's staff"),('oomph','Oomph staff'),('ltf','LTF staff'),
('cellerica_security','Cellerica security guard'),
]
GANG=[('cashcity','member of the Cash City gang'),('fap','member of a street gang (FAP)'),('finalchapter','member of the Final Chapter gang'),('guardia','member of La Guardia gang'),('kingfishers','member of the Kingfishers gang'),
('koltandassoc','member of Kolt & Associates (organized crime)'),('m7mara','member of the M7 Mara gang'),('polillanegra','member of the Polilla Negra gang'),('san4san','member of the San4San gang'),
('coa_cartel','cartel member'),('italian_mafia','Italian mafia member'),('penthouse_security','penthouse security (gang-run)'),('cmp_','gang member'),('fro_','gang member')]
CMPDET={'chop':'chop shop','ectsy':'ecstasy lab','wpnex':'weapons deals'}
AMB=[('sugarbaby','sugar baby (kept by older rich partners)'),('sugardaddy','wealthy sugar daddy'),('nightclubpromoter','nightclub promoter'),('promotergirl','club promoter girl'),
('rydemepremiumdriver','RydeMe premium rideshare driver'),('rydemedriver','RydeMe rideshare driver'),('streetartist','street artist'),('cellericaexecutive','executive at Cellerica'),('cellericarecruit',None),
('cellericaaddict',None),('cellericamansion',None),('criminalscammer','scammer'),('criminal','small-time criminal'),('junkie','homeless addict'),('tweaker','homeless meth addict'),
('vagrant','homeless'),('homeless','homeless'),('retiree','retired'),('snowbird','retired snowbird, wintering in Vice City'),('tourist','tourist on vacation'),('nudist',None),('hospitalpatients',None),
('environmentalprotestors','environmental activist'),('artbuyer','art collector'),('househusbands','stay-at-home husband'),('bigshot','big-shot businessman'),('corporate','corporate professional'),('wealthyoldmoney','old-money heir, doesn\'t need to work'),
('plasticsurgery','socialite'),('pilothobby',None),('gladesmen','swamp hunter / guide'),('swampfolk',None),('recreationalhunters',None),('golfer',None),('yoga',None),('entrepreneurbohemian','bohemian entrepreneur'),
('scubaboat','dive boat crew'),('boatowner',None),('griffithranch','ranch hand at Griffith Ranch'),('vicecityphony','wannabe influencer'),('hypebeast',None),('raver',None),('mudpark',None),('sportsfan',None)]
out=[]
for cat,m in rows:
    if cat in ('Animals','Player & Protagonists'): continue
    if cat=='Story Characters':
        STORY=[('dj_sj_manager',"DJ's manager"),('cellerica_tourguard','Cellerica security guard'),('pilot_smuggler','smuggler pilot'),('delights_dj','DJ at the Delights strip club'),('delights_bartender','bartender at the Delights strip club'),('delights_bouncer','bouncer at the Delights strip club'),('anchor_bartender','bartender at the Anchor'),('hotel_bartender','hotel bartender'),('bar_dancer','dancer at a bar'),('the_dancer','dancer'),('_bartender','bartender'),('_bouncer','bouncer'),('delights_dj','DJ at the Delights strip club'),('delights_bartender','bartender at the Delights strip club'),('delights_bouncer','bouncer at the Delights strip club'),
         ('dj_','DJ'),('_dj','DJ'),('organizer','event organizer'),('race_organizer','race organizer'),('pilot','pilot'),('bookie','bookie'),('barber','barber'),('car_salesman','car salesman'),('statewide_attorney','state attorney'),
         ('parole_officer','parole officer'),('pianist','pianist'),('watchdealer','watch dealer'),('hitman','hitman'),('construction_boss','construction boss'),('shopkeeper','shopkeeper'),('valet','valet'),('farmer','farmer'),
         ('porn_actor','porn actor'),('influencer','influencer'),('deputy',"sheriff's deputy"),('dirtycop','corrupt cop'),('fire_marshal','fire marshal'),('sprunk_worker','Sprunk worker'),('racer','street racer'),
         ('drummer','drummer'),('s4s_artist','artist'),('senators_assistant',"senator's assistant"),('dr_','doctor'),('trailer_flipper','trailer flipper'),('anchor_bartender','bartender at the Anchor'),('hotel_bartender','hotel bartender'),('pool_shark','pool hustler'),('bodyguard','bodyguard'),('tourguard','tour guard')]
        for k,v in STORY:
            if k in m: out.append((cat,m,v)); break
        continue
    t=m.lower(); job=None
    if cat=='Gangs':
        for k,v in GANG:
            if k in t:
                job=v
                if k=='fro_': job='gang member working at a front business'
                if k=='cmp_':
                    for kk,vv in CMPDET.items():
                        if kk in t: job='gang member (works the gang\'s '+vv+')'
                break
        if '_grd_' in t: job=(job or 'gang member')+', on guard duty'
        if '_ldr_' in t: job=(job or 'gang')+' (leader)'
        if 'cooks' in t: job='meth cook for the San4San gang'
    elif cat in('Service & Workers','Police & Law') or t.startswith('s_'):
        for k,v in JOBS:
            if k in t: job=v if v else ''; break
        if job is None and cat=='Police & Law':
            if 'fire_marshal' in t: job='fire marshal'
            elif 'deputy' in t: job="sheriff's deputy"
            elif 'dirtycop' in t: job='corrupt cop'
            elif 'cops' in t: job='police officer'
            else: job='law enforcement officer'
    elif cat.startswith('Ambient'):
        for k,v in AMB:
            if k in t: job=v if v else ''; break
    elif cat=='Mission & Other':
        if 'mannequin' in t: job='mannequin'
        elif t.startswith('cmp_'):
            job='works for a gang operation'
            for kk,vv in CMPDET.items():
                if kk in t: job='works the gang\'s '+vv; break
        elif t.startswith('fro_'):
            job='works at a business that fronts for a gang'
        elif 'sfh_taxi' in t: job='taxi driver'
    if job: out.append((cat,m,job))
    elif job is None and cat in('Service & Workers','Police & Law','Gangs'):
        print('UNMAPPED',cat,m,file=sys.stderr)
for c,m,j in out: print(f'{m}|{j}')
